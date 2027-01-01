package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"runtime"
	"runtime/debug"
	"slices"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type toolClass int

const (
	classRead toolClass = iota + 1
	classPrepare
	classDestructive
)

const readTimeout = 10 * time.Second

type tool struct {
	name        string
	title       string
	description string
	category    string
	class       toolClass
	scopes      []string
	permissions []string
	offered     func(*Server, ContextSettings) bool
	register    func(*mcp.Server, *caller)
}

type caller struct {
	s        *Server
	userID   string
	clientID string
	grantID  string
	resource string
	granted  []string
	settings ContextSettings
}

type access struct {
	perms   db.RolePermission
	granted []string
}

func (a access) has(scope string) bool {
	return slices.Contains(a.granted, scope) && rolePermits(a.perms, scope)
}

// schemas is shared by every context: it holds Go types only.
var schemas = mcp.NewSchemaCache()

var registry = slices.Concat(hostTools, packageTools, patchTools)

func findTool(name string) (tool, bool) {
	i := slices.IndexFunc(registry, func(t tool) bool { return t.name == name })
	if i < 0 {
		return tool{}, false
	}
	return registry[i], true
}

func (t tool) validate() error {
	if t.class < classRead || t.class > classDestructive {
		return errors.New("no class")
	}
	if len(t.scopes) == 0 {
		return errors.New("no scopes")
	}
	for _, scope := range t.scopes {
		if _, known := scopePermissions[scope]; !known {
			return errors.New("unknown scope " + scope)
		}
	}
	for _, name := range t.permissions {
		if _, known := rolePermissions[name]; !known {
			return errors.New("unknown permission " + name)
		}
	}
	return nil
}

func (t tool) permits(p db.RolePermission) bool {
	for _, scope := range t.scopes {
		if !rolePermits(p, scope) {
			return false
		}
	}
	for _, name := range t.permissions {
		if !hasPermission(p, name) {
			return false
		}
	}
	return len(t.scopes) > 0
}

func (t tool) available(s *Server, settings ContextSettings) bool {
	if slices.Contains(t.scopes, PatchingWrite) && !settings.PatchingWrite {
		return false
	}
	return t.offered == nil || t.offered(s, settings)
}

func (t tool) annotations() *mcp.ToolAnnotations {
	a := &mcp.ToolAnnotations{Title: t.title, DestructiveHint: boolPtr(t.class == classDestructive), OpenWorldHint: boolPtr(t.class == classDestructive)}
	a.ReadOnlyHint = t.class == classRead
	a.IdempotentHint = t.class != classPrepare
	return a
}

func define[In, Out any](t tool, enums map[string][]string, run func(context.Context, *caller, access, In) (Out, error)) tool {
	if err := t.validate(); err != nil {
		panic("MCP tool " + t.name + ": " + err.Error())
	}
	input := inputSchema[In](t.name, enums)
	t.register = func(server *mcp.Server, c *caller) {
		mcp.AddTool(server, &mcp.Tool{Name: t.name, Title: t.title, Description: t.description, Annotations: t.annotations(), InputSchema: input},
			func(ctx context.Context, _ *mcp.CallToolRequest, in In) (*mcp.CallToolResult, Out, error) {
				var zero Out
				leave, err := c.s.slots.enter(ctx, c.s.db.DB(ctx).MaxConns(), c.userID)
				if err != nil {
					return nil, zero, err
				}
				defer leave()
				a, err := c.check(ctx, t)
				if err != nil {
					return nil, zero, err
				}
				if t.class == classRead {
					var cancel context.CancelFunc
					ctx, cancel = context.WithTimeout(ctx, readTimeout)
					defer cancel()
				}
				out, err := run(ctx, c, a, in)
				if err != nil {
					return nil, zero, err
				}
				return nil, out, nil
			})
	}
	return t
}

func inputSchema[In any](name string, enums map[string][]string) *jsonschema.Schema {
	schema, err := jsonschema.For[In](nil)
	if err != nil {
		panic(fmt.Sprintf("MCP tool %s: %v", name, err))
	}
	for field, values := range enums {
		property := schema.Properties[field]
		if property == nil || reflect.ValueOf(values).Len() == 0 {
			panic(fmt.Sprintf("MCP tool %s: no input %s", name, field))
		}
		for _, v := range values {
			property.Enum = append(property.Enum, v)
		}
	}
	return schema
}

// check reads the user's role again, decides, and records the call. A call that cannot be recorded is refused.
func (c *caller) check(ctx context.Context, t tool) (access, error) {
	a := access{granted: c.granted}
	_, perms, err := userPermissions(ctx, store.NewMCPOAuthStore(c.s.db).Conn(ctx), c.userID)
	if err == nil {
		a.perms = perms
		if len(missingScopes(c.granted, t.scopes)) > 0 || !t.permits(perms) || !t.available(c.s, c.settings) {
			err = errDenied
		}
	}
	oauth := store.NewMCPOAuthStore(c.s.db).Conn(ctx)
	if auditErr := oauth.RecordActivity(ctx, c.userID, c.clientID, t.name, err == nil); auditErr != nil {
		return access{}, errors.New("unable to record MCP access")
	}
	if usedErr := oauth.TouchGrant(ctx, c.grantID); usedErr != nil {
		return access{}, errors.New("unable to record MCP access")
	}
	c.s.log.Info("MCP tool call", "user_id", c.userID, "client_id", c.clientID, "tool", t.name, "allowed", err == nil, "resource", c.resource)
	if ue := (unavailableError{}); errors.As(err, &ue) {
		return access{}, errors.New("PatchMon is temporarily unavailable; try again")
	}
	return a, err
}

// newToolServer builds the tools for one request. tools/list leaves out what the role can never use, so scopes that a step-up can add stay visible.
func (c *caller) newToolServer(perms db.RolePermission) *mcp.Server {
	server := mcp.NewServer(&mcp.Implementation{Name: "patchmon", Title: "PatchMon", Version: serverVersion()}, &mcp.ServerOptions{
		Instructions: instructions,
		Capabilities: &mcp.ServerCapabilities{Tools: &mcp.ToolCapabilities{}},
		SchemaCache:  schemas,
		SetCacheable: func(_ context.Context, _ mcp.Request, cache *mcp.Cacheable) { cache.CacheScope = "private" },
	})
	for _, t := range registry {
		if t.available(c.s, c.settings) {
			t.register(server, c)
		}
	}
	server.AddReceivingMiddleware(func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (result mcp.Result, err error) {
			// The SDK runs calls in goroutines of its own, where a panic would stop the process for every context.
			defer func() {
				if p := recover(); p != nil {
					result, err = c.afterPanic(method, req, p)
				}
			}()
			result, err = next(ctx, method, req)
			if list, ok := result.(*mcp.ListToolsResult); ok && err == nil {
				list.Tools = slices.DeleteFunc(slices.Clone(list.Tools), func(listed *mcp.Tool) bool {
					t, known := findTool(listed.Name)
					return !known || !t.permits(perms)
				})
			}
			return result, err
		}
	})
	return server
}

var (
	errInternal       = errors.New("PatchMon could not finish this call because of an internal error. An administrator can find it in the server log")
	errInternalSubmit = errors.New("PatchMon hit an internal error, so the outcome of this submission is unknown. Call submit_selected_updates again with the same preview_id: that is safe and never starts a second job")
)

// afterPanic logs no input: a panic value can hold some, so only the text of runtime errors is kept.
func (c *caller) afterPanic(method string, req mcp.Request, p any) (mcp.Result, error) {
	what := fmt.Sprintf("%T", p)
	if re, ok := p.(runtime.Error); ok {
		what = re.Error()
	}
	name := ""
	if call, ok := req.(*mcp.CallToolRequest); ok && call.Params != nil {
		if t, known := findTool(call.Params.Name); known {
			name = t.name
		}
	}
	c.s.log.Error("MCP call panicked", "method", method, "tool", name, "user_id", c.userID, "client_id", c.clientID, "panic", what, "stack", string(debug.Stack()))
	if method != "tools/call" {
		return nil, errInternal
	}
	answer := errInternal
	if t, known := findTool(name); known && slices.Contains(t.scopes, PatchingWrite) {
		answer = errInternalSubmit
	}
	result := &mcp.CallToolResult{}
	result.SetError(answer)
	return result, nil
}

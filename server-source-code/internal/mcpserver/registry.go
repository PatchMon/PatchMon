package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"reflect"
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
				if t.class != classDestructive {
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

// check reads the role, the settings and the grant again, because the call may have waited for its place, decides, and
// records the call. A call that cannot be recorded is refused.
func (c *caller) check(ctx context.Context, t tool) (access, error) {
	a := access{granted: c.granted}
	oauth := store.NewMCPOAuthStore(c.s.db).Conn(ctx)
	settings, settingsErr := c.s.contextSettings(ctx)
	if settingsErr != nil {
		return access{}, errors.New("unable to read the MCP settings")
	}
	live, usedErr := oauth.TouchGrant(ctx, c.grantID)
	if usedErr != nil {
		return access{}, errors.New("unable to record MCP access")
	}
	_, perms, err := userPermissions(ctx, oauth, c.userID)
	if err == nil {
		a.perms = perms
		if !live || !settings.Enabled || len(missingScopes(c.granted, t.scopes)) > 0 || !t.permits(perms) || !t.available(c.s, settings) {
			err = errDenied
		}
	}
	if auditErr := oauth.RecordActivity(ctx, c.userID, c.clientID, t.name, err == nil); auditErr != nil {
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
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			result, err := next(ctx, method, req)
			if list, ok := result.(*mcp.ListToolsResult); ok && err == nil {
				list.Tools = slices.DeleteFunc(slices.Clone(list.Tools), func(listed *mcp.Tool) bool {
					t, known := findTool(listed.Name)
					return !known || !t.permits(perms)
				})
			}
			return result, err
		}
	})
	server.AddReceivingMiddleware(c.s.containPanics(*c))
	return server
}

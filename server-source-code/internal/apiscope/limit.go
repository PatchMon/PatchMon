package apiscope

import "context"

type limitKey struct{}

type noteKey struct{}

// WithGroups keeps a request to the hosts of groups. A nil list means every host, an empty one none.
func WithGroups(ctx context.Context, groups []string) context.Context {
	return context.WithValue(ctx, limitKey{}, groups)
}

// Groups returns the host groups a request is limited to, or nil for every host.
func Groups(ctx context.Context) []string {
	groups, _ := ctx.Value(limitKey{}).([]string)
	return groups
}

// Limited reports whether a request is limited to host groups.
func Limited(ctx context.Context) bool { return Groups(ctx) != nil }

// Credential is the credential a request was made with.
type Credential struct{ ID, Name string }

type credentialKey struct{}

// WithCredential notes which credential started the work of a request.
func WithCredential(ctx context.Context, c Credential) context.Context {
	return context.WithValue(ctx, credentialKey{}, c)
}

// CredentialOf returns the ID and name of the request's credential, or nil for work a person started.
func CredentialOf(ctx context.Context) (id, name *string) {
	c, ok := ctx.Value(credentialKey{}).(Credential)
	if !ok {
		return nil, nil
	}
	return &c.ID, &c.Name
}

// WithNotes lets the request's handler add to its audit entry.
func WithNotes(ctx context.Context, notes map[string]any) context.Context {
	return context.WithValue(ctx, noteKey{}, notes)
}

// Note adds what a write did to its audit entry.
func Note(ctx context.Context, key string, value any) {
	if notes, ok := ctx.Value(noteKey{}).(map[string]any); ok {
		notes[key] = value
	}
}

// Notes returns what the request's audit entry says so far, or nil for a read.
func Notes(ctx context.Context) map[string]any {
	notes, _ := ctx.Value(noteKey{}).(map[string]any)
	return notes
}

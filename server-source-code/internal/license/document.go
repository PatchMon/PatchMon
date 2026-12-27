package license

import (
	"context"
	"slices"

	"github.com/PatchMon/PatchMon/server-source-code/internal/license/licfmt"
)

// OnlineDocument returns the context's licence document when it is a usable online licence carrying module, else "".
// ctx must carry the context's database; host is "" in single-context mode.
func (s *Service) OnlineDocument(ctx context.Context, host, module string) string {
	ctx, host = s.holder(ctx, host)
	v := s.verified(ctx, host)
	if !v.Usable() || v.Payload == nil || v.Payload.Mode != licfmt.ModeOnline || !slices.Contains(v.Modules, module) {
		return ""
	}
	st, err := s.store.State(ctx)
	if err != nil {
		return ""
	}
	return st.Token
}

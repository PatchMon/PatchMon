package context

import (
	"bytes"
	stdctx "context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"testing"
)

func fakeRegistry(entries []*Entry, aliases []aliasRow, aliasErr error) (*Registry, *bytes.Buffer) {
	var buf bytes.Buffer
	r := &Registry{byHost: map[string]*Entry{}, log: slog.New(slog.NewTextHandler(&buf, nil))}
	r.loadEntries = func(stdctx.Context) ([]*Entry, error) {
		out := make([]*Entry, len(entries))
		for i, e := range entries {
			c := *e
			c.Aliases = nil
			out[i] = &c
		}
		return out, nil
	}
	r.loadAliases = func(stdctx.Context) ([]aliasRow, error) { return aliases, aliasErr }
	return r, &buf
}

func twoContexts() []*Entry {
	return []*Entry{
		{ID: "c1", Host: "ctx1.example.test", DatabaseURL: "postgresql://u:p@127.0.0.1:1/one"},
		{ID: "c2", Host: "ctx2.example.test", DatabaseURL: "postgresql://u:p@127.0.0.1:1/two"},
	}
}

func mustRefresh(t *testing.T, r *Registry) {
	t.Helper()
	if err := r.refresh(stdctx.Background()); err != nil {
		t.Fatalf("refresh: %v", err)
	}
}

func TestAliasResolvesToTheSameEntry(t *testing.T) {
	r, _ := fakeRegistry(twoContexts(), []aliasRow{{"patch.customer.test", "c1"}}, nil)
	mustRefresh(t, r)

	canonical := r.GetByHost("ctx1.example.test")
	alias := r.GetByHost("Patch.Customer.Test")
	if canonical == nil || alias != canonical {
		t.Fatalf("alias must resolve to the sign-up hostname's entry, got %p and %p", alias, canonical)
	}
	if canonical.Host != "ctx1.example.test" {
		t.Fatalf("Host must stay the sign-up hostname, got %q", canonical.Host)
	}
	if !slices.Equal(canonical.Aliases, []string{"patch.customer.test"}) {
		t.Fatalf("Aliases = %v", canonical.Aliases)
	}
	if other := r.GetByHost("ctx2.example.test"); other == nil || other == canonical || len(other.Aliases) != 0 {
		t.Fatal("the other context must be untouched")
	}
	if got := r.CanonicalHost("patch.customer.test"); got != "ctx1.example.test" {
		t.Fatalf("CanonicalHost(alias) = %q", got)
	}
	for _, same := range []string{"ctx1.example.test", " CTX1.example.test", "unknown.example.test", ""} {
		if got := r.CanonicalHost(same); got != same {
			t.Fatalf("CanonicalHost(%q) = %q, want it unchanged", same, got)
		}
	}
}

func TestNoAliasRowsLeavesTheMapAsBefore(t *testing.T) {
	r, buf := fakeRegistry(twoContexts(), nil, nil)
	mustRefresh(t, r)
	if len(r.byHost) != 2 || r.byHost["ctx1.example.test"].ID != "c1" || r.byHost["ctx2.example.test"].ID != "c2" {
		t.Fatalf("map = %v", r.byHost)
	}
	for _, e := range r.byHost {
		if e.Aliases != nil {
			t.Fatalf("%s has aliases %v", e.Host, e.Aliases)
		}
	}
	if buf.Len() != 0 {
		t.Fatalf("nothing should be logged, got %s", buf.String())
	}
}

func TestAliasRefusals(t *testing.T) {
	for name, tc := range map[string]struct {
		aliases []aliasRow
		absent  []string
		log     string
	}{
		"another context's sign-up hostname": {
			aliases: []aliasRow{{"ctx2.example.test", "c1"}},
			log:     "another hostname already in use",
		},
		"another context's sign-up hostname in another case": {
			aliases: []aliasRow{{"CTX2.example.test", "c1"}},
			log:     "refused",
		},
		"claimed by two contexts": {
			aliases: []aliasRow{{"patch.customer.test", "c1"}, {"patch.customer.test", "c2"}},
			absent:  []string{"patch.customer.test"},
			log:     "more than one context claims it",
		},
		"claimed by two contexts in different case": {
			aliases: []aliasRow{{"patch.customer.test", "c1"}, {"Patch.Customer.Test", "c2"}},
			absent:  []string{"patch.customer.test"},
			log:     "more than one context claims it",
		},
		"context not active": {
			aliases: []aliasRow{{"patch.customer.test", "c9"}},
			absent:  []string{"patch.customer.test"},
			log:     "its context is not loaded",
		},
		"upper case": {
			aliases: []aliasRow{{"Patch.Customer.Test", "c1"}},
			absent:  []string{"patch.customer.test"},
			log:     "not a plain lower-case hostname",
		},
		"trailing dot": {
			aliases: []aliasRow{{"patch.customer.test.", "c1"}},
			absent:  []string{"patch.customer.test.", "patch.customer.test"},
			log:     "not a plain lower-case hostname",
		},
		"port": {
			aliases: []aliasRow{{"patch.customer.test:443", "c1"}},
			absent:  []string{"patch.customer.test:443", "patch.customer.test"},
			log:     "not a plain lower-case hostname",
		},
		"list": {
			aliases: []aliasRow{{"a.customer.test,ctx2.example.test", "c1"}},
			absent:  []string{"a.customer.test,ctx2.example.test", "a.customer.test"},
			log:     "not a plain lower-case hostname",
		},
		"wildcard": {
			aliases: []aliasRow{{"*.customer.test", "c1"}},
			absent:  []string{"*.customer.test"},
			log:     "not a plain lower-case hostname",
		},
		"address": {
			aliases: []aliasRow{{"192.0.2.10", "c1"}},
			absent:  []string{"192.0.2.10"},
			log:     "not a plain lower-case hostname",
		},
		"single label": {
			aliases: []aliasRow{{"localhost", "c1"}},
			absent:  []string{"localhost"},
			log:     "not a plain lower-case hostname",
		},
		"empty": {
			aliases: []aliasRow{{"", "c1"}},
			log:     "not a plain lower-case hostname",
		},
		"unicode": {
			aliases: []aliasRow{{"pätch.customer.test", "c1"}},
			absent:  []string{"pätch.customer.test"},
			log:     "not a plain lower-case hostname",
		},
	} {
		t.Run(name, func(t *testing.T) {
			r, buf := fakeRegistry(twoContexts(), tc.aliases, nil)
			mustRefresh(t, r)
			c1, c2 := r.GetByHost("ctx1.example.test"), r.GetByHost("ctx2.example.test")
			if c1 == nil || c1.ID != "c1" || c2 == nil || c2.ID != "c2" {
				t.Fatal("sign-up hostnames must keep resolving to their own context")
			}
			if len(c1.Aliases) != 0 || len(c2.Aliases) != 0 || len(r.byHost) != 2 {
				t.Fatalf("no alias may be loaded, map has %d keys", len(r.byHost))
			}
			for _, h := range tc.absent {
				if r.GetByHost(h) != nil {
					t.Fatalf("%q must not resolve", h)
				}
			}
			if !strings.Contains(buf.String(), tc.log) {
				t.Fatalf("want a warning containing %q, got %s", tc.log, buf.String())
			}
		})
	}
}

func TestAliasRepeatedForOneContextLoadsOnce(t *testing.T) {
	r, _ := fakeRegistry(twoContexts(), []aliasRow{{"patch.customer.test", "c1"}, {"patch.customer.test", "c1"}, {"ctx1.example.test", "c1"}}, nil)
	mustRefresh(t, r)
	if e := r.GetByHost("patch.customer.test"); e == nil || e.ID != "c1" || !slices.Equal(e.Aliases, []string{"patch.customer.test"}) {
		t.Fatalf("entry = %+v", e)
	}
}

func TestAliasQueryErrorKeepsSignUpHostnames(t *testing.T) {
	r, buf := fakeRegistry(twoContexts(), []aliasRow{{"patch.customer.test", "c1"}}, nil)
	mustRefresh(t, r)
	if r.GetByHost("patch.customer.test") == nil {
		t.Fatal("alias should be loaded first")
	}

	boom := errors.New(`relation "tenant_domains" does not exist`)
	r.loadAliases = func(stdctx.Context) ([]aliasRow, error) { return nil, boom }
	mustRefresh(t, r)
	mustRefresh(t, r)
	if r.GetByHost("patch.customer.test") != nil {
		t.Fatal("a failed alias query must leave no alias resolving")
	}
	if len(r.ListHosts()) != 2 || r.GetByHost("ctx1.example.test") == nil || r.GetByHost("ctx2.example.test") == nil {
		t.Fatal("sign-up hostnames must survive a failed alias query")
	}
	if n := strings.Count(buf.String(), "custom domains not loaded"); n != 1 {
		t.Fatalf("want one warning for a repeated failure, got %d: %s", n, buf.String())
	}

	r.loadAliases = func(stdctx.Context) ([]aliasRow, error) { return []aliasRow{{"patch.customer.test", "c1"}}, nil }
	mustRefresh(t, r)
	if r.GetByHost("patch.customer.test") == nil {
		t.Fatal("alias must return once the query works again")
	}
}

func TestAliasQueryErrorAtStartIsNotFatal(t *testing.T) {
	r, _ := fakeRegistry(twoContexts(), nil, errors.New(`column d.status does not exist`))
	if err := r.refresh(stdctx.Background()); err != nil {
		t.Fatalf("a failed alias query must not fail the refresh: %v", err)
	}
	if len(r.ListHosts()) != 2 {
		t.Fatal("contexts must be loaded")
	}
}

func TestEntryQueryErrorKeepsThePreviousMap(t *testing.T) {
	r, _ := fakeRegistry(twoContexts(), []aliasRow{{"patch.customer.test", "c1"}}, nil)
	mustRefresh(t, r)
	r.loadEntries = func(stdctx.Context) ([]*Entry, error) { return nil, errors.New("down") }
	if err := r.refresh(stdctx.Background()); err == nil {
		t.Fatal("want the entry query error")
	}
	if r.GetByHost("ctx1.example.test") == nil || r.GetByHost("patch.customer.test") == nil {
		t.Fatal("a failed refresh must keep the previous map")
	}
}

func TestListHostsReturnsEachContextOnce(t *testing.T) {
	r, _ := fakeRegistry(twoContexts(), []aliasRow{{"patch.customer.test", "c1"}, {"b.customer.test", "c2"}}, nil)
	mustRefresh(t, r)
	hosts := r.ListHosts()
	slices.Sort(hosts)
	if !slices.Equal(hosts, []string{"ctx1.example.test", "ctx2.example.test"}) {
		t.Fatalf("ListHosts = %v", hosts)
	}
}

func TestAliasGoesDarkWhenItsRowIsNoLongerReturned(t *testing.T) {
	r, _ := fakeRegistry(twoContexts(), []aliasRow{{"patch.customer.test", "c1"}}, nil)
	mustRefresh(t, r)
	r.loadAliases = func(stdctx.Context) ([]aliasRow, error) { return nil, nil }
	mustRefresh(t, r)
	if r.GetByHost("patch.customer.test") != nil || len(r.GetByHost("ctx1.example.test").Aliases) != 0 {
		t.Fatal("alias must stop resolving on the next refresh")
	}
}

func TestEntryGrants(t *testing.T) {
	s := func(v string) *string { return &v }
	for _, tc := range []struct {
		modules *string
		want    bool
	}{
		{nil, false},
		{s(""), false},
		{s("  "), false},
		{s("*"), false},
		{s(" * "), false},
		{s("core"), false},
		{s("custom_domain_extra"), false},
		{s("x_custom_domain"), false},
		{s("custom_domains"), false},
		{s("Custom_Domain"), false},
		{s("CUSTOM_DOMAIN"), false},
		{s("custom domain"), false},
		{s("custom_domain"), true},
		{s("core,custom_domain"), true},
		{s("core, custom_domain ,pmvas"), true},
	} {
		got := EntryGrants(&Entry{Modules: tc.modules}, "custom_domain")
		if got != tc.want {
			v := "<nil>"
			if tc.modules != nil {
				v = *tc.modules
			}
			t.Errorf("EntryGrants(%q) = %v, want %v", v, got, tc.want)
		}
	}
	if EntryGrants(nil, "custom_domain") {
		t.Error("nil entry must grant nothing")
	}
	for _, key := range []string{"", "*"} {
		if EntryGrants(&Entry{Modules: s("*,,custom_domain")}, key) {
			t.Errorf("key %q must never be granted", key)
		}
	}
}

package convert

import (
	"fmt"
	"strings"

	"patchmon-agent/internal/integrations/compliance/winbaseline"
)

type parser struct {
	s     string
	pos   int
	check winbaseline.Check
}

func parseExpr(s string, c winbaseline.Check) (winbaseline.Expr, error) {
	p := &parser{s: s, check: c}
	e, err := p.expr()
	if err != nil {
		return winbaseline.Expr{}, fmt.Errorf("%w in %q", err, s)
	}
	p.space()
	if p.pos != len(p.s) {
		return winbaseline.Expr{}, fmt.Errorf("unexpected text at %d in %q", p.pos, s)
	}
	return e, nil
}

func (p *parser) space() {
	for p.pos < len(p.s) && (p.s[p.pos] == ' ' || p.s[p.pos] == '\t') {
		p.pos++
	}
}

func (p *parser) eat(c byte) bool {
	p.space()
	if p.pos < len(p.s) && p.s[p.pos] == c {
		p.pos++
		return true
	}
	return false
}

func (p *parser) word() string {
	p.space()
	start := p.pos
	for p.pos < len(p.s) && !strings.ContainsRune("(),' ", rune(p.s[p.pos])) {
		p.pos++
	}
	return p.s[start:p.pos]
}

func (p *parser) literal() (string, bool, error) {
	if !p.eat('\'') {
		return p.word(), false, nil
	}
	end := strings.IndexByte(p.s[p.pos:], '\'')
	if end < 0 {
		return "", false, fmt.Errorf("unterminated string")
	}
	v := p.s[p.pos : p.pos+end]
	p.pos += end + 1
	return v, true, nil
}

func (p *parser) literals() ([]string, error) {
	var out []string
	for {
		v, quoted, err := p.literal()
		if err != nil {
			return nil, err
		}
		if !quoted {
			return nil, fmt.Errorf("expected a quoted value, got %q", v)
		}
		out = append(out, v)
		if !p.eat(',') {
			return out, nil
		}
	}
}

func (p *parser) exprs() ([]winbaseline.Expr, error) {
	var out []winbaseline.Expr
	for {
		e, err := p.expr()
		if err != nil {
			return nil, err
		}
		out = append(out, e)
		if !p.eat(',') {
			return out, nil
		}
	}
}

func (p *parser) expr() (winbaseline.Expr, error) {
	name := p.word()
	if !p.eat('(') {
		return winbaseline.Expr{}, fmt.Errorf("expected ( after %q", name)
	}
	e, err := p.call(name)
	if err != nil {
		return winbaseline.Expr{}, err
	}
	if !p.eat(')') {
		return winbaseline.Expr{}, fmt.Errorf("expected ) after %s", name)
	}
	return e, nil
}

func (p *parser) call(name string) (winbaseline.Expr, error) {
	switch name {
	case "Equals":
		v, quoted, err := p.literal()
		if err != nil {
			return winbaseline.Expr{}, err
		}
		if !quoted && v == "null" {
			return winbaseline.Expr{Op: winbaseline.OpMissing}, nil
		}
		if !quoted {
			if _, err := parseInt(v); err != nil {
				return winbaseline.Expr{}, fmt.Errorf("expected a number, got %q", v)
			}
			return eq(v), nil
		}
		return p.quotedEquals(v)
	case "Range":
		var bound [2]*int64
		for i := range bound {
			if i > 0 && !p.eat(',') {
				return winbaseline.Expr{}, fmt.Errorf("range needs two bounds")
			}
			w := p.word()
			if w == "" {
				continue
			}
			n, err := parseInt(w)
			if err != nil {
				return winbaseline.Expr{}, err
			}
			bound[i] = &n
		}
		if bound[0] == nil && bound[1] == nil {
			return winbaseline.Expr{}, fmt.Errorf("range has no bounds")
		}
		return between(bound[0], bound[1]), nil
	case "OneOf", "AllOf", "Not":
		args, err := p.exprs()
		if err != nil {
			return winbaseline.Expr{}, err
		}
		op := map[string]string{"OneOf": winbaseline.OpAny, "AllOf": winbaseline.OpAll, "Not": winbaseline.OpNot}[name]
		return winbaseline.Expr{Op: op, Args: args}, nil
	case "Contains", "ContainsAtMost", "ContainsAtLeast", "ContainsExactly":
		vals, err := p.literals()
		if err != nil {
			return winbaseline.Expr{}, err
		}
		op := map[string]string{"Contains": winbaseline.OpContains, "ContainsAtMost": winbaseline.OpAtMost, "ContainsAtLeast": winbaseline.OpAtLeast, "ContainsExactly": winbaseline.OpSame}[name]
		if p.check.Kind == winbaseline.KindRight {
			vals = trimSIDs(vals)
		}
		return set(op, vals), nil
	}
	return winbaseline.Expr{}, fmt.Errorf("unknown comparison %q", name)
}

func (p *parser) quotedEquals(v string) (winbaseline.Expr, error) {
	switch {
	case p.check.Kind == winbaseline.KindRight:
		return set(winbaseline.OpSame, trimSIDs(strings.Split(v, ","))), nil
	case p.check.Type == "REG_MULTI_SZ":
		var items []string
		for _, s := range strings.Split(v, ",") {
			if s = strings.ReplaceAll(strings.TrimSpace(s), `\\`, `\`); s != "" {
				items = append(items, s)
			}
		}
		return set(winbaseline.OpSame, items), nil
	case p.check.Type == "REG_BINARY":
		h, err := binaryHex(v)
		if err != nil {
			return winbaseline.Expr{}, err
		}
		return eq(h), nil
	}
	return eq(v), nil
}

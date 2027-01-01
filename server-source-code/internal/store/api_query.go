package store

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/PatchMon/PatchMon/server-source-code/internal/apiscope"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
)

const apiFilterMax = 200

// APIParamError names a query parameter of the scoped API that is not valid.
type APIParamError string

func (e APIParamError) Error() string { return "Invalid value for " + string(e) }

// ErrAPINotLimited means a read for a limited credential was not kept to its host groups.
var ErrAPINotLimited = errors.New("a read is not kept to the credential's host groups")

// APIQuery builds one read of the scoped API. Its select list names the fields of the answer, so a column that is added later
// never reaches an API client by itself.
type APIQuery struct {
	params  url.Values
	groups  []string
	args    []any
	where   []string
	columns string
	from    string
	order   string
	kept    bool
	large   bool
	invalid string
}

// NewAPIQuery starts a read for the credential in ctx. Its filters read params.
func NewAPIQuery(ctx context.Context, params url.Values) *APIQuery {
	return &APIQuery{params: params, groups: apiscope.Groups(ctx)}
}

// Limited reports whether the credential is limited to host groups.
func (q *APIQuery) Limited() bool { return q.groups != nil }

// Arg adds a value and returns its placeholder.
func (q *APIQuery) Arg(v any) string {
	q.args = append(q.args, v)
	return "$" + strconv.Itoa(len(q.args))
}

// Hosts is the condition that keeps a host ID to the credential's host groups.
func (q *APIQuery) Hosts(hostID string) string {
	q.kept = true
	if q.groups == nil {
		return "TRUE"
	}
	return hostID + " IN (SELECT host_id FROM host_group_memberships WHERE host_group_id = ANY(" + q.Arg(q.groups) + "::text[]))"
}

// Groups is the condition that keeps a host group ID to the credential's host groups.
func (q *APIQuery) Groups(groupID string) string {
	q.kept = true
	if q.groups == nil {
		return "TRUE"
	}
	return groupID + " = ANY(" + q.Arg(q.groups) + "::text[])"
}

// Where adds a condition.
func (q *APIQuery) Where(condition string) *APIQuery {
	q.where = append(q.where, condition)
	return q
}

// Filter adds a condition when the query parameter has a value. %s in the condition is that value.
func (q *APIQuery) Filter(param, condition string) *APIQuery {
	v := q.params.Get(param)
	if v == "" {
		return q
	}
	if len(v) > apiFilterMax {
		q.invalid = param
		return q
	}
	return q.Where(strings.ReplaceAll(condition, "%s", q.Arg(v)+"::text"))
}

// OneOf is Filter for a parameter with a fixed set of values.
func (q *APIQuery) OneOf(param, condition string, values ...string) *APIQuery {
	v := q.params.Get(param)
	if v == "" {
		return q
	}
	for _, known := range values {
		if v == known {
			return q.Filter(param, condition)
		}
	}
	q.invalid = param
	return q
}

// Flag adds yes or no for a parameter that is true or false.
func (q *APIQuery) Flag(param, yes, no string) *APIQuery {
	switch q.params.Get(param) {
	case "":
	case "true":
		q.Where(yes)
	case "false":
		q.Where(no)
	default:
		q.invalid = param
	}
	return q
}

// Large marks rows that can hold a long text, whose size is measured before they are read.
func (q *APIQuery) Large() *APIQuery {
	q.large = true
	return q
}

// Select sets what is read, and in which order.
func (q *APIQuery) Select(columns, from, order string) *APIQuery {
	q.columns, q.from, q.order = columns, from, order
	return q
}

// Err says why the read cannot run.
func (q *APIQuery) Err() error {
	if q.invalid != "" {
		return APIParamError(q.invalid)
	}
	if q.Limited() && !q.kept {
		return ErrAPINotLimited
	}
	return nil
}

var placeholder = regexp.MustCompile(`\$\d+`)

// numbered renumbers the placeholders of sql and leaves out the values that it does not use, which Postgres would refuse.
func (q *APIQuery) numbered(sql string) (string, []any) {
	at := map[string]string{}
	var args []any
	out := placeholder.ReplaceAllStringFunc(sql, func(p string) string {
		if at[p] == "" {
			n, _ := strconv.Atoi(p[1:])
			args = append(args, q.args[n-1])
			at[p] = "$" + strconv.Itoa(len(args))
		}
		return at[p]
	})
	return out, args
}

func (q *APIQuery) sql(columns string) string {
	where := ""
	if len(q.where) > 0 {
		where = " WHERE (" + strings.Join(q.where, ") AND (") + ")"
	}
	return "SELECT " + columns + " FROM " + q.from + where
}

const apiTotal = "api_total"

func (q *APIQuery) paged(page, limit int) string {
	return q.sql(q.columns+", COUNT(*) OVER () AS "+apiTotal) + " ORDER BY " + q.order + fmt.Sprintf(" LIMIT %d OFFSET %d", limit, (page-1)*limit)
}

// Size returns the rows and the bytes of text that a page takes, or zero for a read that is not Large.
func (q *APIQuery) Size(ctx context.Context, d *database.DB, page, limit int) (rows, text int64, err error) {
	if !q.large || q.Err() != nil {
		return 0, 0, nil
	}
	sql := q.sql(q.columns)
	if limit > 0 {
		sql += " ORDER BY " + q.order + fmt.Sprintf(" LIMIT %d OFFSET %d", limit, (page-1)*limit)
	}
	sql, args := q.numbered(`SELECT COUNT(*), COALESCE(SUM(octet_length(t::text)), 0)::bigint FROM (` + sql + `) t`)
	err = d.RawQueryRow(ctx, sql, args...).Scan(&rows, &text)
	return rows, text, err
}

// Page reads a page and counts all rows in one pass.
func (q *APIQuery) Page(ctx context.Context, d *database.DB, page, limit int) (rows []map[string]any, total int64, err error) {
	if err := q.Err(); err != nil {
		return nil, 0, err
	}
	rows, err = q.run(ctx, d, q.paged(page, limit))
	if err != nil {
		return nil, 0, err
	}
	for _, row := range rows {
		total, _ = row[apiTotal].(int64)
		delete(row, apiTotal)
	}
	if len(rows) == 0 && page > 1 {
		sql, args := q.numbered("SELECT COUNT(*) FROM (" + q.sql(q.columns) + ") counted")
		err = d.RawQueryRow(ctx, sql, args...).Scan(&total)
	}
	return rows, total, err
}

// All reads every row.
func (q *APIQuery) All(ctx context.Context, d *database.DB) ([]map[string]any, error) {
	if err := q.Err(); err != nil {
		return nil, err
	}
	sql := q.sql(q.columns)
	if q.order != "" {
		sql += " ORDER BY " + q.order
	}
	return q.run(ctx, d, sql)
}

func (q *APIQuery) run(ctx context.Context, d *database.DB, sql string) ([]map[string]any, error) {
	sql, args := q.numbered(sql)
	rows, err := d.Raw(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	items, err := pgx.CollectRows(rows, pgx.RowToMap)
	if items == nil {
		items = []map[string]any{}
	}
	return items, err
}

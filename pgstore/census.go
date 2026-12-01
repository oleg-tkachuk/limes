package pgstore

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/oleg-tkachuk/limes"
)

// A record's revoked column says whether it is revoked, itself or through
// an ancestor still on record, as IsRevoked's walk up answers it: a
// revocation entry marks its record and every record below it, and a record
// inserted under a marked one is marked (migrate/ddl/migrations/015_revoked_flag.sql).
// The census and ListRecords read it, so neither walks the revocations.

// Census implements limes.RecordCensus, limes.RecordLister and
// limes.RecordListingReader — limes.RecordReporter is the last two —
// over the store's capability records.
type Census struct {
	conn
}

// NewCensus returns a record census over cfg.DB, whose schema migrate.Run
// created.
func NewCensus(cfg Config) (*Census, error) {
	c, err := newConn(cfg)
	if err != nil {
		return nil, err
	}
	return &Census{c}, nil
}

// sqlCountRecordsHead and sqlCountRecordsTail surround the conditions of
// a count (countSQL): of tenant $1 alone, unless the count is of every
// tenant the scope admits, and of each selector set. They count the
// records grouped by tenant ($2) and principal type ($3),
// at $4 with the window ending at $5, then pages them past the cursor's
// place ($6, a flag, then $7 and $8) in CountRecords' order: tenant, then
// principal type, each ascending bytewise. A group not named is one value —
// the nil uuid or ” — so every column orders and compares.
//
// A disposition is one of revoked, then expired — no expiry, or not after
// $4 — then active.
const sqlCountRecordsHead = `
WITH counts AS (
    SELECT
        CASE WHEN $2::boolean THEN c.tenant_id ELSE '00000000-0000-0000-0000-000000000000'::pg_catalog.uuid END AS tenant_id,
        CASE WHEN $3::boolean THEN c.principal_type ELSE '' END AS principal_type,
        count(*) AS total,
        count(*) FILTER (WHERE NOT c.revoked AND c.expires_at > $4) AS active,
        count(*) FILTER (WHERE NOT c.revoked AND (c.expires_at IS NULL OR c.expires_at <= $4)) AS expired,
        count(*) FILTER (WHERE c.revoked) AS revoked,
        count(*) FILTER (WHERE c.parent_id IS NOT NULL) AS delegated,
        count(*) FILTER (WHERE NOT c.revoked AND c.expires_at > $4 AND c.expires_at <= $5) AS expiring_soon
    FROM ` + schema + `.capabilities c
    WHERE true`

const sqlCountRecordsTail = `
    GROUP BY 1, 2
)
SELECT tenant_id, principal_type, total, active, expired, revoked, delegated, expiring_soon
FROM counts
WHERE NOT $6::boolean
   OR (tenant_id, principal_type COLLATE "C") > ($7::pg_catalog.uuid, $8::pg_catalog.text COLLATE "C")
ORDER BY counts.tenant_id, counts.principal_type COLLATE "C"
LIMIT $9`

// countCursor is pgstore's cursor of CountRecords: the last row's place, as
// the query orders by it.
type countCursor struct {
	Tenant uuid.UUID `json:"t"`
	Type   string    `json:"p"`
}

// CountRecords implements limes.RecordCensus, in one transaction: scoped to
// the tenant the request names (Config.CheckScope), or to every tenant with
// AllTenants, which a scope admitting fewer is refused for with
// limes.ErrScopeMismatch rather than counted as all.
func (c *Census) CountRecords(ctx context.Context, req limes.CountRecordsRequest) (limes.Page[limes.RecordCount], error) {
	if err := req.Validate(); err != nil {
		return limes.Page[limes.RecordCount]{}, err
	}
	args, err := c.countArgs(req)
	if err != nil {
		return limes.Page[limes.RecordCount]{}, err
	}
	limit := limes.PageLimit(req.Limit)
	var out []limes.RecordCount
	count := func(tx pgx.Tx) error {
		query, args := countSQL(req, append(args, limit+1))
		rows, err := tx.Query(ctx, query, args...)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, scanCount)
		return err
	}
	if req.AllTenants {
		err = c.inEveryTenantReadTx(ctx, count)
	} else {
		err = c.inTenantReadTx(ctx, req.TenantID, count)
	}
	if err != nil {
		return limes.Page[limes.RecordCount]{}, err
	}
	if len(out) <= limit {
		return limes.Page[limes.RecordCount]{Items: out}, nil
	}
	out = out[:limit]
	last := out[len(out)-1]
	return limes.Page[limes.RecordCount]{Items: out, Next: countCursor{Tenant: last.TenantID, Type: string(last.PrincipalType)}.encode()}, nil
}

// selector is one selector's condition: its column, and the value it must
// hold.
type selector struct {
	column string
	value  any
}

// selection is the values the bulk revocation's selectors take, as each
// request that selects by them names them: one left empty matches every
// record.
type selection struct {
	subject, onBehalfOf, clientID, session, subjectIssuer string
	run                                                   uuid.UUID
}

// selectorConditions are the selectors of sel set, in the order their
// conditions are added.
func selectorConditions(sel selection) []selector {
	var out []selector
	for _, s := range []struct{ column, value string }{
		{columnSubject, sel.subject}, {columnOnBehalfOf, sel.onBehalfOf},
		{columnClientID, sel.clientID}, {columnSession, sel.session},
		{columnSubjectIssuer, sel.subjectIssuer},
	} {
		if s.value != "" {
			out = append(out, selector{s.column, s.value})
		}
	}
	if sel.run != uuid.Nil() {
		out = append(out, selector{columnRunID, sel.run})
	}
	return out
}

// countSQL is the count req asks for, its arguments args — countArgs' and
// the limit — then a condition's each: the tenant's, unless every tenant's
// is counted, and each selector's set, so each shape of count is a plan of
// its own, as listRecordsSQL's are.
func countSQL(req limes.CountRecordsRequest, args []any) (string, []any) {
	w := &whereBuilder{args: args}
	w.q.WriteString(sqlCountRecordsHead)
	if req.AllTenants {
		// $1 is NULL then, and named still, so its type is known.
		w.q.WriteString("\n      AND $1::pg_catalog.uuid IS NULL")
	} else {
		w.q.WriteString("\n      AND c.tenant_id = $1")
	}
	for _, sel := range selectorConditions(selection{
		subject: req.Subject, onBehalfOf: req.OnBehalfOf, clientID: req.ClientID,
		session: req.Session, subjectIssuer: req.SubjectIssuer, run: req.RunID,
	}) {
		w.and(sel.column+" = $%d", sel.value)
	}
	w.q.WriteString(sqlCountRecordsTail)
	return w.q.String(), w.args
}

// countArgs is req as sqlCountRecordsHead takes it, all but the limit,
// refusing a cursor it cannot read.
func (c *Census) countArgs(req limes.CountRecordsRequest) ([]any, error) {
	var after countCursor
	if req.Cursor != "" {
		var err error
		if after, err = decodeCountCursor(req.Cursor); err != nil {
			return nil, err
		}
	}
	var tenant *uuid.UUID
	if !req.AllTenants {
		tenant = &req.TenantID
	}
	now := c.clock()
	return []any{
		tenant, req.ByTenant, req.ByPrincipalType, now, now.Add(req.ExpiringWithin),
		req.Cursor != "", after.Tenant, after.Type,
	}, nil
}

// scanCount reads one group's counts.
func scanCount(row pgx.CollectableRow) (limes.RecordCount, error) {
	var n limes.RecordCount
	var kind string
	if err := row.Scan(&n.TenantID, &kind, &n.Total, &n.Active, &n.Expired, &n.Revoked, &n.Delegated, &n.ExpiringSoon); err != nil {
		return limes.RecordCount{}, err
	}
	n.PrincipalType = limes.PrincipalType(kind)
	return n, nil
}

// encode is the cursor as CountRecords hands it out: opaque, URL-safe.
func (c countCursor) encode() string { return encodeCursor(c) }

// decodeCountCursor reads a cursor encode wrote; anything else is
// ErrInvalidRequest.
func decodeCountCursor(s string) (countCursor, error) {
	var c countCursor
	if err := decodeCursor(s, &c); err != nil || !storableText(c.Type) {
		return countCursor{}, fmt.Errorf("%w: pgstore: record count cursor %q", limes.ErrInvalidRequest, s)
	}
	return c, nil
}

// sqlListRecords is ListRecords' query before its filters: tenant $1's
// records, each with its own revocation entry, read by its key for each
// record of the page (the OFFSET keeps the planner from joining every
// entry instead), and its disposition at $2 by the census's rules: revoked,
// then expired, then active.
// listRecordsSQL adds a condition for each filter the request sets and
// none for the rest, so each shape of request is a statement, and a plan, of
// its own: one that pages by subject reads capabilities_principal, one that
// pages a tenant or a principal type the index of migration 014, and one
// of some dispositions the partial index of 017 for their revoked flag.
var sqlListRecords = sqlRecordListing + `
WHERE c.tenant_id = $1`

// sqlListEveryTenantsRecords is sqlListRecords across every tenant: $1, no
// tenant, keeps the arguments in place. A page reads the primary key in id
// order, the filters applied on the way, rather than every tenant's rows
// sorted; no index leads with a filter but the tenant.
var sqlListEveryTenantsRecords = sqlRecordListing + `
WHERE $1::pg_catalog.uuid IS NULL`

// sqlRecordListing is a record listing's columns, from capabilities c and
// its own revocation entry, its disposition at $2, and for a record revoked
// only through an ancestor the entry of the nearest ancestor that has one:
// what ListRecords and GetRecordListing read alike, so both give a record
// one disposition. The walk up runs for those records alone, a parent a
// step by its key, and stops at the first ancestor with an entry, at one no
// longer on record, or past limes.MaxDelegationDepth generations, as
// IsRevoked's does: a parent_id written by hand into a cycle would
// otherwise walk for ever.
var sqlRecordListing = fmt.Sprintf(`
SELECT c.capability, c.issued_by, c.session, c.subject_issuer, v.revoked_at, v.note, v.actor, v.cascaded, CASE
    WHEN c.revoked THEN 'revoked'
    WHEN c.expires_at IS NULL OR c.expires_at <= $2 THEN 'expired'
    ELSE 'active'
END,
a.capability_id, a.revoked_at, a.note, a.actor, a.cascaded
FROM `+schema+`.capabilities c
LEFT JOIN LATERAL (
    SELECT revoked_at, note, actor, cascaded FROM `+schema+`.revocations WHERE capability_id = c.id OFFSET 0
) v ON true
LEFT JOIN LATERAL (
    WITH RECURSIVE up (id, generation) AS (
        SELECT c.parent_id, 1 WHERE c.revoked AND v.revoked_at IS NULL AND c.parent_id IS NOT NULL
      UNION ALL
        SELECT p.parent_id, up.generation + 1
        FROM `+schema+`.capabilities p JOIN up ON p.id = up.id
        WHERE p.parent_id IS NOT NULL
          AND up.generation <= %d
          AND NOT EXISTS (SELECT 1 FROM `+schema+`.revocations e WHERE e.capability_id = up.id)
    )
    SELECT r.capability_id, r.revoked_at, r.note, r.actor, r.cascaded
    FROM up JOIN `+schema+`.revocations r ON r.capability_id = up.id
    ORDER BY up.generation
    LIMIT 1
) a ON true`, limes.MaxDelegationDepth)

// sqlGetRecordListing is the listing of the record of id $1 at $2.
var sqlGetRecordListing = sqlRecordListing + `
WHERE c.id = $1`

// GetRecordListing implements limes.RecordListingReader: the record of id
// with its disposition by the store's clock, as ListRecords gives it, in a
// transaction of the call's scope, as GetRecord reads it; a record out of
// that scope is not found.
func (c *Census) GetRecordListing(ctx context.Context, id uuid.UUID) (limes.RecordListing, error) {
	var l limes.RecordListing
	err := c.inReadTx(ctx, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, sqlGetRecordListing, id, c.clock())
		if err != nil {
			return err
		}
		l, err = pgx.CollectExactlyOneRow(rows, scanListing)
		return err
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return limes.RecordListing{}, limes.ErrNotFound
	}
	return l, err
}

// dispositionWhere is each disposition as a condition on a record's own
// columns at $2, so that a listing of some dispositions reads the index of
// the revoked flag they have (migrate/ddl/migrations/017_revoked_indexes.sql).
var dispositionWhere = map[limes.RecordDisposition]string{
	limes.RecordDispositionActive:  "(NOT c.revoked AND c.expires_at > $2)",
	limes.RecordDispositionExpired: "(NOT c.revoked AND (c.expires_at IS NULL OR c.expires_at <= $2))",
	limes.RecordDispositionRevoked: "c.revoked",
}

// listRecordsSQL is sqlListRecords — or sqlListEveryTenantsRecords, with
// AllTenants — with req's filters, past the cursor's id after when it is
// not nil, ordered and limited, and its arguments: the tenant, none across
// every tenant, now, then each filter's in turn.
func listRecordsSQL(req limes.ListRecordsRequest, now time.Time, after *uuid.UUID, limit int) (string, []any) {
	if req.AllTenants {
		w := &whereBuilder{args: []any{nil, now}}
		w.q.WriteString(sqlListEveryTenantsRecords)
		return w.filtered(req, after, limit)
	}
	w := &whereBuilder{args: []any{req.TenantID, now}}
	w.q.WriteString(sqlListRecords)
	return w.filtered(req, after, limit)
}

// filtered is the query w began with req's filters, past after, ordered and
// limited, and its arguments.
func (w *whereBuilder) filtered(req limes.ListRecordsRequest, after *uuid.UUID, limit int) (string, []any) {
	if req.PrincipalType != limes.PrincipalTypeUnspecified {
		w.and("c.principal_type = $%d", string(req.PrincipalType))
	}
	if req.Subject != "" {
		w.and("c.subject = $%d", req.Subject)
	}
	if req.SubjectPrefix != "" {
		w.and("starts_with(c.subject, $%d)", req.SubjectPrefix)
	}
	for _, sel := range selectorConditions(selection{
		onBehalfOf: req.OnBehalfOf, clientID: req.ClientID, session: req.Session,
		subjectIssuer: req.SubjectIssuer, run: req.RunID,
	}) {
		w.and(sel.column+" = $%d", sel.value)
	}
	if len(req.Dispositions) > 0 {
		fmt.Fprintf(&w.q, "\n  AND %s", dispositionsWhere(req))
	}
	order := w.orderAfter(req.Order, after)
	w.args = append(w.args, limit)
	fmt.Fprintf(&w.q, "\nORDER BY c.id %s\nLIMIT $%d", order, len(w.args))
	return w.q.String(), w.args
}

// whereBuilder is a query whose conditions add their arguments in order.
type whereBuilder struct {
	q    strings.Builder
	args []any
}

// and adds cond, which names its argument as $%d, with arg.
func (w *whereBuilder) and(cond string, arg any) {
	w.args = append(w.args, arg)
	fmt.Fprintf(&w.q, "\n  AND "+cond, len(w.args))
}

// orderAfter adds the condition of a page past after in order, and is the
// direction the page is sorted in.
func (w *whereBuilder) orderAfter(order limes.ListOrder, after *uuid.UUID) string {
	if order == limes.ListOrderDescending {
		if after != nil {
			w.and("c.id < $%d", *after)
		}
		return "DESC"
	}
	if after != nil {
		w.and("c.id > $%d", *after)
	}
	return "ASC"
}

// dispositionsWhere is the condition of the dispositions req admits. Not
// revoked, as both of its own dispositions are, when it admits no revoked
// record: the planner proves the partial index from that conjunct, not from
// the disjunction.
func dispositionsWhere(req limes.ListRecordsRequest) string {
	var conds []string
	for _, d := range []limes.RecordDisposition{limes.RecordDispositionActive, limes.RecordDispositionExpired, limes.RecordDispositionRevoked} {
		if req.Admits(d) {
			conds = append(conds, dispositionWhere[d])
		}
	}
	if !req.Admits(limes.RecordDispositionRevoked) {
		return "NOT c.revoked AND (" + strings.Join(conds, " OR ") + ")"
	}
	return "(" + strings.Join(conds, " OR ") + ")"
}

// listCursor is pgstore's cursor of ListRecords: the last record's id, and
// the order and the filters it was handed out for (filtersKey).
type listCursor struct {
	After   uuid.UUID       `json:"a"`
	Order   limes.ListOrder `json:"o"`
	Filters string          `json:"f"`
}

// filtersKey names the filters of req: its tenant, principal type,
// subject, subject prefix, on-behalf-of, client, session, agent run and
// dispositions, these in any order and repeated or not, and AllTenants. A
// cursor holds it, so one handed back with other filters — or for another
// tenant, or for every tenant where one is asked for — is refused rather
// than paged on from its id under them, which would be neither listing.
// AllTenants and the subject issuer are named only when set, so a tenant's
// cursor handed out before they existed still pages.
func filtersKey(req limes.ListRecordsRequest) string {
	dispositions := slices.Clone(req.Dispositions)
	slices.Sort(dispositions)
	key := []any{req.TenantID, req.PrincipalType, req.Subject, req.SubjectPrefix, slices.Compact(dispositions), req.OnBehalfOf, req.ClientID, req.Session, req.RunID}
	if req.AllTenants {
		key = append(key, req.AllTenants)
	}
	if req.SubjectIssuer != "" {
		key = append(key, req.SubjectIssuer)
	}
	raw, err := json.Marshal(key)
	if err != nil {
		panic(err) // strings and a list of strings always encode
	}
	sum := sha256.Sum256(raw)
	return base64.RawURLEncoding.EncodeToString(sum[:16])
}

// ListRecords implements limes.RecordLister in one transaction, scoped to
// the tenant the request names (Config.CheckScope), as ListByPrincipal is —
// or, with AllTenants, to reading every tenant (WithAllTenantsReadOnly or
// WithAllTenants), as CountRecords across them is: a narrower scope is
// refused with limes.ErrScopeMismatch, never narrowed to its tenant.
func (c *Census) ListRecords(ctx context.Context, req limes.ListRecordsRequest) (limes.Page[limes.RecordListing], error) {
	if err := req.Validate(); err != nil {
		return limes.Page[limes.RecordListing]{}, err
	}
	var after *uuid.UUID
	if req.Cursor != "" {
		k, err := decodeListCursor(req.Cursor, req)
		if err != nil {
			return limes.Page[limes.RecordListing]{}, err
		}
		after = &k.After
	}
	limit := limes.PageLimit(req.Limit)
	query, args := listRecordsSQL(req, c.clock(), after, limit+1)
	out := []limes.RecordListing{}
	list := func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, query, args...)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, scanListing)
		return err
	}
	var err error
	if req.AllTenants {
		err = c.inEveryTenantReadTx(ctx, list)
	} else {
		err = c.inTenantReadTx(ctx, req.TenantID, list)
	}
	if err != nil {
		return limes.Page[limes.RecordListing]{}, err
	}
	if len(out) <= limit {
		return limes.Page[limes.RecordListing]{Items: out}, nil
	}
	out = out[:limit]
	next := listCursor{After: out[len(out)-1].Record.Capability.ID, Order: req.Order, Filters: filtersKey(req)}
	return limes.Page[limes.RecordListing]{Items: out, Next: encodeCursor(next)}, nil
}

// scanListing reads one row of sqlListRecords.
func scanListing(row pgx.CollectableRow) (limes.RecordListing, error) {
	var capability, issuedBy []byte
	var session, subjectIssuer *string
	var revokedAt *time.Time
	var note, actor *string
	var cascaded *bool
	var disposition string
	var ancestor *uuid.UUID
	var ancestorAt *time.Time
	var ancestorNote, ancestorActor *string
	var ancestorCascaded *bool
	if err := row.Scan(&capability, &issuedBy, &session, &subjectIssuer, &revokedAt, &note, &actor, &cascaded, &disposition,
		&ancestor, &ancestorAt, &ancestorNote, &ancestorActor, &ancestorCascaded); err != nil {
		return limes.RecordListing{}, err
	}
	c, err := decodeCapability(capability)
	if err != nil {
		return limes.RecordListing{}, err
	}
	p, err := decodePrincipal(issuedBy)
	if err != nil {
		return limes.RecordListing{}, err
	}
	l := limes.RecordListing{Record: limes.Record{Capability: c, IssuedBy: p}, Disposition: limes.RecordDisposition(disposition)}
	if session != nil {
		l.Record.Session = *session
	}
	if subjectIssuer != nil {
		l.Record.SubjectIssuer = *subjectIssuer
	}
	if revokedAt != nil {
		l.Record.Revocation = &limes.Revocation{RevokedAt: *revokedAt, Note: *note, Actor: *actor, Cascaded: *cascaded}
	}
	switch {
	case l.Disposition != limes.RecordDispositionRevoked:
	case l.Record.Revocation != nil:
		l.StoppedBy = &limes.CapabilityRevocation{CapabilityID: c.ID, Revocation: *l.Record.Revocation}
	case ancestor != nil:
		l.StoppedBy = &limes.CapabilityRevocation{CapabilityID: *ancestor, Revocation: limes.Revocation{
			RevokedAt: *ancestorAt, Note: *ancestorNote, Actor: *ancestorActor, Cascaded: *ancestorCascaded,
		}}
	}
	return l, nil
}

// decodeListCursor reads a cursor ListRecords handed out for req's order and
// filters. One of the other order or of other filters is ErrCursorMismatch,
// anything that is no cursor ErrInvalidRequest.
func decodeListCursor(s string, req limes.ListRecordsRequest) (listCursor, error) {
	var k listCursor
	if err := decodeCursor(s, &k); err != nil || k.After == uuid.Nil() {
		return listCursor{}, fmt.Errorf("%w: pgstore: record list cursor %q", limes.ErrInvalidRequest, s)
	}
	if k.Order != req.Order || k.Filters != filtersKey(req) {
		return listCursor{}, fmt.Errorf("%w: pgstore: record list cursor %q", limes.ErrCursorMismatch, s)
	}
	return k, nil
}

var (
	_ limes.RecordCensus        = (*Census)(nil)
	_ limes.RecordLister        = (*Census)(nil)
	_ limes.RecordListingReader = (*Census)(nil)
	_ limes.RecordReporter      = (*Census)(nil)
)

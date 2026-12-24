package migrate

import (
	"context"
	"errors"
	"strings"
	"testing"
	"unicode"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/oleg-tkachuk/limes/pgstore/internal/pgschema"
	"github.com/oleg-tkachuk/limes/pgstore/migrate/ddl"
)

// writesAllRole is a role granted pgschema.WriteAllDataRole, which writes
// the version table with no privilege on it that the table's ACL shows.
const writesAllRole = "limes_writes_all"

// newWritesAll creates writesAllRole on conn, a superuser's, as a member of
// pgschema.WriteAllDataRole, and drops it, and what it was granted in
// conn's database, after t.
func newWritesAll(t *testing.T, conn *pgx.Conn) {
	t.Helper()
	role := pgx.Identifier{writesAllRole}.Sanitize()
	t.Cleanup(func() {
		_, _ = conn.Exec(context.Background(), "DROP OWNED BY "+role)
		_, _ = owner.Exec(context.Background(), "DROP ROLE IF EXISTS "+role)
	})
	for _, stmt := range []string{
		"DROP ROLE IF EXISTS " + role,
		"CREATE ROLE " + role + " NOSUPERUSER NOBYPASSRLS",
		"GRANT " + pgschema.WriteAllDataRole + " TO " + role,
	} {
		if _, err := conn.Exec(t.Context(), stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
}

// revokeWriteAll is the words of the remedy that take a membership of
// pgschema.WriteAllDataRole back, and sqlRevokeWritesAll that remedy for
// writesAllRole, which no revoke on the version table can stand in for.
const (
	revokeWriteAll     = "REVOKE " + pgschema.WriteAllDataRole
	sqlRevokeWritesAll = revokeWriteAll + " FROM " + writesAllRole
)

// A runtime role that may write every table through
// pgschema.WriteAllDataRole may write the version, a step past one never
// applied, so once it is granted the store is refused as for a write
// granted on the table: by Run, naming the role and how to take the
// membership back, and by Setup and a step, which a tool applies. Run
// migrates once the membership is revoked.
func TestARuntimeRoleThatWritesEveryTableIsRefused(t *testing.T) {
	conn := freshConn(t)
	ctx := t.Context()
	newWritesAll(t, conn)
	opts := Options{RuntimeRoles: []string{writesAllRole}}
	if err := Run(ctx, conn, opts); err != nil {
		t.Fatalf("Run granting a member of %s for the first time = %v", pgschema.WriteAllDataRole, err)
	}
	err := Run(ctx, conn, opts)
	if !errors.Is(err, ErrSchemaOwner) {
		t.Fatalf("Run with a runtime role that is a member of %s = %v, want ErrSchemaOwner", pgschema.WriteAllDataRole, err)
	}
	for _, want := range []string{writesAllRole, revokeWriteAll} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("Run = %q, want it to name %q", err, want)
		}
	}
	steps, err := Steps()
	if err != nil {
		t.Fatal(err)
	}
	for name, sql := range map[string]string{"Setup": ddl.Setup(), "a step": steps[len(steps)-1].SQL()} {
		_, err := conn.Exec(ctx, sql)
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != pgschema.SQLStateNotOwner {
			t.Errorf("%s with a runtime role that is a member of %s = %v, want SQLSTATE %s", name, pgschema.WriteAllDataRole, err, pgschema.SQLStateNotOwner)
			continue
		}
		if !strings.Contains(pgErr.Hint, writesAllRole) {
			t.Errorf("%s's hint %q does not name %s", name, pgErr.Hint, writesAllRole)
		}
	}
	if _, err := conn.Exec(ctx, sqlRevokeWritesAll); err != nil {
		t.Fatal(err)
	}
	if err := Run(ctx, conn, opts); err != nil {
		t.Errorf("Run after %s = %v", sqlRevokeWritesAll, err)
	}
}

// runtimeGroup is a group role Options.RuntimeRoles names, and
// servingLogin a login serving as it; groupAdmin administers the group, as a
// CREATEROLE role does the roles it creates, with none of its privileges.
const (
	runtimeGroup = "limes_runtime_group"
	servingLogin = "limes_serving_login"
	groupAdmin   = "limes_group_admin"
)

// newRoles creates each of roles on conn, a superuser's, and drops it, and
// what it was granted in conn's database, after t.
func newRoles(t *testing.T, conn *pgx.Conn, roles ...string) {
	t.Helper()
	for _, name := range roles {
		role := pgx.Identifier{name}.Sanitize()
		t.Cleanup(func() {
			_, _ = conn.Exec(context.Background(), "DROP OWNED BY "+role)
			_, _ = owner.Exec(context.Background(), "DROP ROLE IF EXISTS "+role)
		})
		for _, stmt := range []string{"DROP ROLE IF EXISTS " + role, "CREATE ROLE " + role + " NOSUPERUSER NOBYPASSRLS"} {
			if _, err := conn.Exec(t.Context(), stmt); err != nil {
				t.Fatalf("%s: %v", stmt, err)
			}
		}
	}
}

// A login serving as a runtime group role, and a member of
// pgschema.WriteAllDataRole, may write the version as a runtime role granted
// that membership itself may, so the store is refused for it by Run, naming
// it, and by Setup and a step. A role that only administers the group holds
// none of its privileges on the table and leaves the store to migrate.
func TestALoginServingAsARuntimeGroupThatWritesEveryTableIsRefused(t *testing.T) {
	conn := freshConn(t)
	ctx := t.Context()
	newRoles(t, conn, runtimeGroup, servingLogin, groupAdmin)
	opts := Options{RuntimeRoles: []string{runtimeGroup}}
	for _, stmt := range []string{
		"GRANT " + runtimeGroup + " TO " + groupAdmin + " WITH ADMIN TRUE, INHERIT FALSE, SET FALSE",
		"GRANT " + pgschema.WriteAllDataRole + " TO " + groupAdmin,
	} {
		if _, err := conn.Exec(ctx, stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
	for range 2 {
		if err := Run(ctx, conn, opts); err != nil {
			t.Fatalf("Run beside a role administering %s that is a member of %s = %v", runtimeGroup, pgschema.WriteAllDataRole, err)
		}
	}
	for _, stmt := range []string{"GRANT " + runtimeGroup + " TO " + servingLogin, "GRANT " + pgschema.WriteAllDataRole + " TO " + servingLogin} {
		if _, err := conn.Exec(ctx, stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
	err := Run(ctx, conn, opts)
	if !errors.Is(err, ErrSchemaOwner) || !strings.Contains(err.Error(), servingLogin) {
		t.Fatalf("Run with a login of %s that is a member of %s = %v, want ErrSchemaOwner naming %s", runtimeGroup, pgschema.WriteAllDataRole, err, servingLogin)
	}
	if strings.Contains(err.Error(), groupAdmin) {
		t.Errorf("Run = %q, names %s, which holds none of %s's privileges", err, groupAdmin, runtimeGroup)
	}
	steps, err := Steps()
	if err != nil {
		t.Fatal(err)
	}
	for name, sql := range map[string]string{"Setup": ddl.Setup(), "a step": steps[len(steps)-1].SQL()} {
		_, err := conn.Exec(ctx, sql)
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != pgschema.SQLStateNotOwner || !strings.Contains(pgErr.Hint, servingLogin) {
			t.Errorf("%s with a login of %s that is a member of %s = %v, want SQLSTATE %s naming %s", name, runtimeGroup, pgschema.WriteAllDataRole, err, pgschema.SQLStateNotOwner, servingLogin)
		}
	}
	if _, err := conn.Exec(ctx, revokeWriteAll+" FROM "+servingLogin); err != nil {
		t.Fatal(err)
	}
	if err := Run(ctx, conn, opts); err != nil {
		t.Errorf("Run after revoking %s's membership = %v", servingLogin, err)
	}
}

// middleGroup is a role a login may SET ROLE to that inherits from
// runtimeGroup, and superRole a superuser it may SET ROLE to.
const (
	middleGroup = "limes_middle_group"
	superRole   = "limes_super"
)

// A login that serves as a runtime group role by SET ROLE alone, to it or to
// a role inheriting from it, writes the version through
// pgschema.WriteAllDataRole as one that inherits from it does, so Run
// refuses the store for it. One that may only act as a superuser, which
// holds every role's privileges, serves as no runtime role.
func TestALoginServingByRoleSwitchThatWritesEveryTableIsRefused(t *testing.T) {
	const setOnly = " WITH INHERIT FALSE, SET TRUE"
	for _, tc := range []struct {
		name    string
		grants  []string
		refused bool
	}{
		{"SET ROLE alone", []string{"GRANT " + runtimeGroup + " TO " + servingLogin + setOnly}, true},
		{"a NOINHERIT login", []string{"ALTER ROLE " + servingLogin + " NOINHERIT", "GRANT " + runtimeGroup + " TO " + servingLogin}, true},
		{"SET ROLE to a role inheriting from the group", []string{
			"GRANT " + runtimeGroup + " TO " + middleGroup + " WITH INHERIT TRUE, SET FALSE",
			"GRANT " + middleGroup + " TO " + servingLogin + setOnly,
		}, true},
		{"SET ROLE to a superuser", []string{"ALTER ROLE " + superRole + " SUPERUSER", "GRANT " + superRole + " TO " + servingLogin + setOnly}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			conn := freshConn(t)
			ctx := t.Context()
			newRoles(t, conn, runtimeGroup, middleGroup, superRole, servingLogin)
			opts := Options{RuntimeRoles: []string{runtimeGroup}}
			if err := Run(ctx, conn, opts); err != nil {
				t.Fatal(err)
			}
			for _, stmt := range append(tc.grants, "GRANT "+pgschema.WriteAllDataRole+" TO "+servingLogin) {
				if _, err := conn.Exec(ctx, stmt); err != nil {
					t.Fatalf("%s: %v", stmt, err)
				}
			}
			err := Run(ctx, conn, opts)
			if !tc.refused {
				if err != nil {
					t.Errorf("Run = %v, want it to pass", err)
				}
				return
			}
			if !errors.Is(err, ErrSchemaOwner) || !strings.Contains(err.Error(), servingLogin) {
				t.Errorf("Run = %v, want ErrSchemaOwner naming %s", err, servingLogin)
			}
		})
	}
}

// A member of pgschema.WriteAllDataRole holding no privilege on the
// version table — a managed service's administrative role is one — is no
// role the store is served as, and leaves the store to migrate.
func TestAMemberOfWriteAllDataWithNoGrantIsLeftAlone(t *testing.T) {
	conn := freshConn(t)
	ctx := t.Context()
	newWritesAll(t, conn)
	for range 2 {
		if err := Run(ctx, conn, Options{}); err != nil {
			t.Fatalf("Run beside a member of %s granted nothing = %v", pgschema.WriteAllDataRole, err)
		}
	}
	if _, err := conn.Exec(ctx, ddl.Setup()); err != nil {
		t.Errorf("Setup beside a member of %s granted nothing = %v", pgschema.WriteAllDataRole, err)
	}
}

// controlGrantees are roles whose names a refusal must not carry as they
// are, each with the name as the refusal writes it, inside the quotes
// REVOKE takes it in: a line feed and a terminal escape, a backslash that
// would otherwise make that rendering ambiguous, which a role named so has
// the same rendering as the line feed's but must stay a name of its own, a
// right-to-left override that would reorder the text around it, and a
// quote, which REVOKE takes doubled.
var controlGrantees = []struct{ name, escaped string }{
	{"limes\ngrantee\x1b[31m", `"limes\x0agrantee\x1b[31m"`},
	{"limes\\x0agrantee\x1b[31m", `"limes\x5cx0agrantee\x1b[31m"`},
	{"limes\u202egrantee", `"limes\xe2\x80\xaegrantee"`},
	{`limes"grantee`, `"limes""grantee"`},
}

// encodedDatabase is a database of its own a case creates in an encoding
// other than UTF8, and foreignDatabase one it renames a role from, whose
// name is then in that database's encoding; a client in clientEncoding
// reaches both.
const (
	encodedDatabase = "limes_encoded"
	foreignDatabase = "limes_foreign"
	clientEncoding  = "UTF8"
)

// The encodings the cases below name roles and make databases in.
const (
	encodingUTF8     = "UTF8"
	encodingSQLASCII = "SQL_ASCII"
	encodingEUC      = "EUC_JIS_2004"
	encodingWIN1255  = "WIN1255"
	encodingWIN1256  = "WIN1256"
)

// encodedConn is a connection, as the owner, in clientEncoding, to database
// made anew in encoding, dropped when the test ends.
func encodedConn(t *testing.T, database, encoding string) *pgx.Conn {
	t.Helper()
	ctx := t.Context()
	db := pgx.Identifier{database}.Sanitize()
	for _, stmt := range []string{
		"DROP DATABASE IF EXISTS " + db,
		"CREATE DATABASE " + db + " ENCODING '" + encoding + "' TEMPLATE template0 LC_COLLATE 'C' LC_CTYPE 'C'",
	} {
		if _, err := owner.Exec(ctx, stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
	cfg, err := pgx.ParseConfig(ownerDSN)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Database = database
	cfg.RuntimeParams["client_encoding"] = clientEncoding
	conn, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = conn.Close(context.Background())
		_, _ = owner.Exec(context.Background(), "DROP DATABASE IF EXISTS "+db)
	})
	return conn
}

// plainGrantee is the name a role is granted a write under before it is
// renamed.
const plainGrantee = "limes_plain"

// A refusal of the version table keeps ErrSchemaOwner and the guard's
// SQLSTATE, and names its grantee in ASCII alone, whatever the database's
// encoding and whatever encoding the role was named in: a name that is not
// text in the database's own, that holds a byte no client encoding has, or a
// directional mark, which is one byte in a Hebrew or Arabic encoding.
func TestARefusalNamesItsGranteesInAnyEncoding(t *testing.T) {
	for _, tc := range []struct{ name, store, namedIn, grantee, want string }{
		{"a wide character in EUC", encodingEUC, encodingEUC, "limes_角", `"limes_\xb3\xd1"`},
		{"a wide character in SQL_ASCII", encodingSQLASCII, encodingSQLASCII, "limes_角", `"limes_\xe8\xa7\x92"`},
		{"a control character in EUC", encodingEUC, encodingEUC, "limes\x1bgrantee", `"limes\x1bgrantee"`},
		{"a left-to-right mark in WIN1255", encodingWIN1255, encodingWIN1255, "limes\u200egrantee", `"limes\xfdgrantee"`},
		{"a right-to-left mark in WIN1256", encodingWIN1256, encodingWIN1256, "limes\u200fgrantee", `"limes\xfegrantee"`},
		{"a UTF8 name in EUC", encodingEUC, encodingUTF8, "limes_ア", `"limes_\xe3\x82\xa2"`},
		{"a UTF8 name in WIN1255", encodingWIN1255, encodingUTF8, "limes_\u0640", `"limes_\xd9\x80"`},
		{"a WIN1255 name in UTF8", encodingUTF8, encodingWIN1255, "limes\u200fgrantee", `"limes\xfegrantee"`},
		{"a WIN1255 name in UTF8, cut in a character", encodingUTF8, encodingWIN1255, "limes_\u05d3", `"limes_\xe3"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			conn := encodedConn(t, encodedDatabase, tc.store)
			naming := encodedConn(t, foreignDatabase, tc.namedIn)
			ctx := t.Context()
			if err := Run(ctx, conn, Options{}); err != nil {
				t.Fatal(err)
			}
			newRoles(t, conn, plainGrantee)
			if _, err := conn.Exec(ctx, "GRANT INSERT ON "+versionTable+" TO "+plainGrantee); err != nil {
				t.Fatal(err)
			}
			role := pgx.Identifier{tc.grantee}.Sanitize()
			if _, err := naming.Exec(ctx, "ALTER ROLE "+plainGrantee+" RENAME TO "+role); err != nil {
				t.Fatal(err)
			}
			// Named back where it was renamed, so newRoles' cleanup finds it.
			t.Cleanup(func() {
				if _, err := naming.Exec(context.Background(), "ALTER ROLE "+role+" RENAME TO "+plainGrantee); err != nil {
					t.Error(err)
				}
			})
			err := Run(ctx, conn, Options{})
			if !errors.Is(err, ErrSchemaOwner) {
				t.Fatalf("Run beside a write granted to the role = %v, want ErrSchemaOwner", err)
			}
			_, setupErr := conn.Exec(ctx, ddl.Setup())
			var pgErr *pgconn.PgError
			if !errors.As(setupErr, &pgErr) || pgErr.Code != pgschema.SQLStateNotOwner {
				t.Fatalf("Setup beside a write granted to the role = %v, want SQLSTATE %s", setupErr, pgschema.SQLStateNotOwner)
			}
			for name, msg := range map[string]string{"Run": err.Error(), "Setup's hint": pgErr.Hint} {
				if i := strings.IndexFunc(msg, func(r rune) bool { return r > unicode.MaxASCII || r < ' ' }); i >= 0 {
					t.Errorf("%s = %q, carries %q, past ASCII or a control character, as it is", name, msg, msg[i:])
				}
				if !strings.Contains(msg, tc.want) {
					t.Errorf("%s = %q, want the role named as %s", name, msg, tc.want)
				}
			}
		})
	}
}

// A refusal of the version table names a grantee whose name carries a
// control or directional character, a quote or a backslash, with each one
// escaped, through Run and the guard's hint alike, so the error is one line
// that reads in order, moves no terminal's cursor, and names each role
// apart.
func TestARefusalEscapesAGranteesControlCharacters(t *testing.T) {
	conn := freshConn(t)
	ctx := t.Context()
	if err := Run(ctx, conn, Options{}); err != nil {
		t.Fatal(err)
	}
	for _, g := range controlGrantees {
		role := pgx.Identifier{g.name}.Sanitize()
		t.Cleanup(func() {
			_, _ = conn.Exec(context.Background(), "DROP OWNED BY "+role)
			_, _ = owner.Exec(context.Background(), "DROP ROLE IF EXISTS "+role)
		})
		for _, stmt := range []string{"CREATE ROLE " + role, "GRANT UPDATE ON " + versionTable + " TO " + role} {
			if _, err := conn.Exec(ctx, stmt); err != nil {
				t.Fatalf("%s: %v", stmt, err)
			}
		}
	}
	err := Run(ctx, conn, Options{})
	if !errors.Is(err, ErrSchemaOwner) {
		t.Fatalf("Run beside writes granted to the roles = %v, want ErrSchemaOwner", err)
	}
	_, setupErr := conn.Exec(ctx, ddl.Setup())
	var pgErr *pgconn.PgError
	if !errors.As(setupErr, &pgErr) {
		t.Fatalf("Setup beside writes granted to the roles = %v, want a refusal", setupErr)
	}
	for name, msg := range map[string]string{"Run": err.Error(), "Setup's hint": pgErr.Hint} {
		if strings.ContainsAny(msg, "\n\x1b\u202e") {
			t.Errorf("%s = %q, carries a control character as it is", name, msg)
		}
		for _, g := range controlGrantees {
			if !strings.Contains(msg, g.escaped) {
				t.Errorf("%s = %q, want %q named as %s", name, msg, g.name, g.escaped)
			}
		}
	}
}

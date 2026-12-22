package repository

import (
	"database/sql"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/Wei-Shaw/sub2api/migrations"
	"github.com/stretchr/testify/require"
)

// The optional fixture is a fresh, Unix-socket-only PostgreSQL cluster. It
// deliberately does not use the shared repository integration test containers.
func TestLiteProxyWSCapacityMigrationRoundTrip(t *testing.T) {
	socket := os.Getenv("GUTSAI_LITE_PROXY_TEST_SOCKET")
	if socket == "" {
		t.Skip("requires disposable socket GUTSAI_LITE_PROXY_TEST_SOCKET")
	}
	require.True(t, filepath.IsAbs(socket))
	require.True(t, strings.HasPrefix(socket, "/tmp/guts-lite-v3-proxy-test."))
	require.NotContains(t, socket, " ")
	require.NotContains(t, socket, "'")
	require.Equal(t, socket, filepath.Clean(socket))
	port := os.Getenv("GUTSAI_LITE_PROXY_TEST_PORT")
	n, err := strconv.Atoi(port)
	require.NoError(t, err)
	require.Greater(t, n, 1024)
	require.LessOrEqual(t, n, 65535)
	dsn := fmt.Sprintf("host=%s port=%d user=postgres dbname=guts_lite_v3_proxy_fixture sslmode=disable", socket, n)
	db, err := sql.Open("postgres", dsn)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	// Exercise update admission with one available connection as well.
	db.SetMaxOpenConns(1)
	ctx := t.Context()
	var safe bool
	require.NoError(t, db.QueryRowContext(ctx, `SELECT inet_server_addr() IS NULL
		AND current_database()='guts_lite_v3_proxy_fixture' AND current_setting('listen_addresses')=''`).Scan(&safe))
	require.True(t, safe)

	const migration = "315_gutsai_lite_proxy_ws_capacity.sql"
	before := fstest.MapFS{}
	names, err := fs.Glob(migrations.FS, "*.sql")
	require.NoError(t, err)
	for _, name := range names {
		if name == migration {
			continue
		}
		raw, err := fs.ReadFile(migrations.FS, name)
		require.NoError(t, err)
		before[name] = &fstest.MapFile{Data: raw}
	}
	require.NoError(t, applyMigrationsFS(ctx, db, before))

	ledger := func() map[string]string {
		rows, err := db.QueryContext(ctx, "SELECT filename,checksum FROM schema_migrations")
		require.NoError(t, err)
		defer rows.Close()
		got := map[string]string{}
		for rows.Next() {
			var filename, checksum string
			require.NoError(t, rows.Scan(&filename, &checksum))
			got[filename] = checksum
		}
		require.NoError(t, rows.Err())
		return got
	}
	installedBefore := ledger()
	var existing int64
	require.NoError(t, db.QueryRowContext(ctx, `INSERT INTO proxies(name,protocol,host,port,status)
		VALUES ('old-fixture','http','127.0.0.1',19001,'active') RETURNING id`).Scan(&existing))
	var accountIDs []int64
	for _, name := range []string{"fixture-account-1", "fixture-account-2"} {
		var id int64
		require.NoError(t, db.QueryRowContext(ctx, `INSERT INTO accounts(name,platform,type,proxy_id)
			VALUES ($1,'openai','apikey',$2) RETURNING id`, name, existing).Scan(&id))
		accountIDs = append(accountIDs, id)
	}
	require.NoError(t, ApplyMigrations(ctx, db))
	installedAfter := ledger()
	require.Len(t, installedAfter, len(installedBefore)+1)
	require.Contains(t, installedAfter, migration)
	for file, checksum := range installedBefore {
		require.Equal(t, checksum, installedAfter[file], file)
	}
	require.NoError(t, ApplyMigrations(ctx, db))
	require.Equal(t, installedAfter, ledger())

	r := NewPersonalRepository(nil, db, nil)
	read := func() service.LiteProxyNode {
		nodes, err := r.ListLiteProxies(ctx)
		require.NoError(t, err)
		var node service.LiteProxyNode
		for _, item := range nodes {
			if item.ID == existing {
				node = item
			}
		}
		require.Equal(t, existing, node.ID)
		return node
	}
	node := read()
	require.Zero(t, node.MaxWSConnections)
	require.EqualValues(t, 2, node.AccountCount)
	input := service.LiteProxyInput{Name: node.Name, Protocol: node.Protocol, Host: node.Host, Port: node.Port,
		Status: node.Status, Revision: node.Revision}
	created, err := r.SaveLiteProxy(ctx, 0, service.LiteProxyInput{
		Name: "default-fixture", Protocol: "http", Host: "127.0.0.1", Port: 19002, Status: "active",
	})
	require.NoError(t, err)
	require.Zero(t, created.MaxWSConnections)
	limit := 3
	input.MaxWSConnections = &limit
	nodePtr, err := r.SaveLiteProxy(ctx, existing, input)
	require.NoError(t, err)
	require.Equal(t, limit, nodePtr.MaxWSConnections)
	require.Greater(t, nodePtr.Revision, input.Revision)
	_, err = r.SaveLiteProxy(ctx, existing, input)
	require.ErrorIs(t, err, service.ErrLiteProxyChanged)
	resolver := newAccountRepositoryWithSQL(nil, db, nil)
	for _, id := range accountIDs {
		p, err := resolver.ResolveLiteProxy(ctx, id, 0)
		require.NoError(t, err)
		require.Equal(t, existing, p.ID)
		require.Equal(t, limit, p.MaxWSConnections)
	}
	input.Revision, input.MaxWSConnections = nodePtr.Revision, nil
	nodePtr, err = r.SaveLiteProxy(ctx, existing, input)
	require.NoError(t, err)
	require.Equal(t, limit, nodePtr.MaxWSConnections, "an old request cannot clear the capacity")

	require.NoError(t, applyMigrationsFS(ctx, db, before), "the old embedded migration set can still start")
	// The old binary's update statement suppresses unknown fields.
	_, err = db.ExecContext(ctx, `UPDATE proxies SET name=$2,protocol=$3,host=$4,port=$5,status=$6,
		username=CASE WHEN $9 THEN NULL WHEN $7='' THEN username ELSE $7 END,
		password=CASE WHEN $9 THEN NULL WHEN $8='' THEN password ELSE $8 END,
		lite_revision=lite_revision+1,updated_at=now() WHERE id=$1`,
		existing, "old-writer-fixture", input.Protocol, input.Host, input.Port, input.Status, "", "", false)
	require.NoError(t, err)
	node = read()
	require.Equal(t, limit, node.MaxWSConnections)
	require.Equal(t, "old-writer-fixture", node.Name)
	require.Equal(t, installedAfter, ledger(), "binary rollback keeps the forward-compatible migration")

	errRange := func(value int) error {
		_, err := db.ExecContext(ctx, "UPDATE proxies SET max_ws_connections=$2 WHERE id=$1", existing, value)
		return err
	}
	require.Error(t, errRange(-1))
	require.Error(t, errRange(1001))
	zero := 0
	input.Revision, input.MaxWSConnections = node.Revision, &zero
	nodePtr, err = r.SaveLiteProxy(ctx, existing, input)
	require.NoError(t, err)
	require.Zero(t, nodePtr.MaxWSConnections, "explicit zero resets the capacity")
}

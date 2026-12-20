package repository

import (
	"context"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestLiteLoginLease(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()
	repo := &accountRepository{sql: db}
	job := service.LiteLogin{ID: 17, Attempt: 3}
	mock.ExpectQuery("SELECT EXISTS").WithArgs(job.ID, job.Attempt).WillReturnRows(sqlmock.NewRows([]string{"active"}).AddRow(true))
	require.NoError(t, repo.LoginActive(context.Background(), job))
	mock.ExpectQuery("SELECT EXISTS").WithArgs(job.ID, job.Attempt).WillReturnRows(sqlmock.NewRows([]string{"active"}).AddRow(false))
	require.ErrorIs(t, repo.LoginActive(context.Background(), job), service.ErrLiteLoginChanged)
	updated := time.Now().UTC().Truncate(time.Microsecond)
	for _, step := range []string{"login_manual", ""} {
		mock.ExpectQuery(`UPDATE lite_authorizations SET[\s\S]*lease_until=now\(\)\+interval '3 minutes'[\s\S]*id=\$1 AND attempts=\$2 AND status='checking' RETURNING updated_at`).
			WithArgs(job.ID, job.Attempt, step, job.HandoffID).WillReturnRows(sqlmock.NewRows([]string{"updated_at"}).AddRow(updated))
		got, err := repo.LoginProgress(context.Background(), job, step)
		require.NoError(t, err)
		require.Equal(t, updated, got)
	}
	mock.ExpectQuery(`UPDATE lite_authorizations`).WithArgs(job.ID, job.Attempt, "", "").WillReturnRows(sqlmock.NewRows([]string{"updated_at"}))
	_, err = repo.LoginProgress(context.Background(), job, "")
	require.ErrorIs(t, err, service.ErrLiteLoginChanged)
	require.NoError(t, mock.ExpectationsWereMet())
}

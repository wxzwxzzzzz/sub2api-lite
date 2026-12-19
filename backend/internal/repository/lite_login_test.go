package repository

import (
	"context"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestLiteLoginLease(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	repo := &accountRepository{sql: db}
	job := service.LiteLogin{ID: 17, Attempt: 3}
	mock.ExpectQuery("SELECT EXISTS").WithArgs(job.ID, job.Attempt).WillReturnRows(sqlmock.NewRows([]string{"active"}).AddRow(true))
	require.NoError(t, repo.LoginActive(context.Background(), job))
	mock.ExpectQuery("SELECT EXISTS").WithArgs(job.ID, job.Attempt).WillReturnRows(sqlmock.NewRows([]string{"active"}).AddRow(false))
	require.ErrorIs(t, repo.LoginActive(context.Background(), job), service.ErrLiteLoginChanged)
	for _, step := range []string{"login_manual", ""} {
		mock.ExpectExec(`UPDATE lite_authorizations SET[\s\S]*lease_until=now\(\)\+interval '3 minutes'[\s\S]*id=\$1 AND attempts=\$2 AND status='checking'`).
			WithArgs(job.ID, job.Attempt, step, job.HandoffID).WillReturnResult(sqlmock.NewResult(0, 1))
		require.NoError(t, repo.LoginProgress(context.Background(), job, step))
	}
	mock.ExpectExec(`UPDATE lite_authorizations`).WithArgs(job.ID, job.Attempt, "", "").WillReturnResult(sqlmock.NewResult(0, 0))
	require.ErrorIs(t, repo.LoginProgress(context.Background(), job, ""), service.ErrLiteLoginChanged)
	require.NoError(t, mock.ExpectationsWereMet())
}

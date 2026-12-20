package service

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestLiteLoginHandoff(t *testing.T) {
	dir := t.TempDir()
	listener, err := net.Listen("unix", filepath.Join(dir, "desktop.sock"))
	require.NoError(t, err)
	defer func() { _ = listener.Close() }()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	valid := true
	sessions := NewLiteLoginSessions()
	job := LiteLogin{ID: 17, Attempt: 3, AccountID: 89, Name: "示例账号", Email: "user@example.invalid", Sealed: "never-expose"}
	defer sessions.track(job.ID, job.Attempt, cancel, func(context.Context) error {
		if !valid {
			return ErrLiteLoginChanged
		}
		return nil
	})()
	permit := &loginPermit{slots: make(chan struct{}, 1)}
	require.True(t, permit.tryAcquire())
	defer permit.close()
	event := liteLoginEvent{HandoffID: uuid.NewString(), Reason: "security_check", ExpiresAt: time.Now().Add(time.Minute).UnixMilli()}
	updated := time.Now().UTC().Truncate(time.Microsecond)
	require.True(t, sessions.register(ctx, job, dir, event, updated, permit))
	require.Empty(t, permit.slots)
	ref := LiteLoginRef{Attempt: 3, HandoffID: event.HandoffID, Viewer: uuid.NewString()}
	status, err := sessions.Status(ctx, job.ID, ref)
	require.NoError(t, err)
	require.False(t, status.Busy)
	require.Equal(t, event.ExpiresAt, status.ExpiresAt)
	pending := sessions.Pending()
	require.Len(t, pending, 1)
	require.Equal(t, job.Name, pending[0].Name)
	require.Equal(t, job.Email, pending[0].Email)
	require.Equal(t, job.AccountID, pending[0].AccountID)
	require.Equal(t, ref.HandoffID, pending[0].HandoffID)
	require.Equal(t, updated, pending[0].UpdatedAt)
	data, err := json.Marshal(pending)
	require.NoError(t, err)
	require.NotContains(t, string(data), job.Sealed)
	require.NotContains(t, string(data), dir)
	v1, err := sessions.Desktop(ctx, job.ID, ref)
	require.NoError(t, err)
	peer, err := listener.Accept()
	require.NoError(t, err)
	defer func() { _ = peer.Close() }()
	other := ref
	other.Viewer = uuid.NewString()
	_, err = sessions.Desktop(ctx, job.ID, other)
	require.ErrorIs(t, err, ErrLiteLoginBusy)
	require.ErrorIs(t, sessions.Control(ctx, job.ID, LiteLoginCommand{LiteLoginRef: other, Type: "continue"}), ErrLiteLoginControl)
	v1.Close()
	v2, err := sessions.Desktop(ctx, job.ID, other)
	require.NoError(t, err)
	require.True(t, sessions.Pending()[0].Busy)
	defer v2.Close()
	require.ErrorIs(t, sessions.Control(ctx, job.ID, LiteLoginCommand{LiteLoginRef: ref, Type: "continue"}), ErrLiteLoginControl)
	control, err := net.Listen("unix", filepath.Join(dir, event.HandoffID+".sock"))
	require.NoError(t, err)
	rejectCode := make(chan bool, 1)
	rejectCode <- true
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var cmd LiteLoginCommand
		if err := json.NewDecoder(r.Body).Decode(&cmd); err != nil {
			t.Error(err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if cmd.Type == "check" {
			select {
			case <-rejectCode:
				w.Header().Set("X-Verification-Error", "email_code_rejected")
				w.WriteHeader(http.StatusUnprocessableEntity)
			default:
				w.WriteHeader(http.StatusNoContent)
			}
			return
		}
		if v2.Context.Err() == nil {
			t.Error("viewer still active during resume")
		}
		w.WriteHeader(http.StatusNoContent)
	})}
	go func() { _ = server.Serve(control) }()
	defer func() { _ = server.Close() }()
	require.ErrorIs(t, sessions.Control(ctx, job.ID, LiteLoginCommand{LiteLoginRef: other, Type: "continue"}), ErrLiteLoginEmailCode)
	require.NoError(t, v2.Context.Err())
	require.Empty(t, permit.slots)
	permit.slots <- struct{}{}
	require.ErrorIs(t, sessions.Control(ctx, job.ID, LiteLoginCommand{LiteLoginRef: other, Type: "continue"}), ErrLiteLoginCapacity)
	require.NoError(t, v2.Context.Err())
	<-permit.slots
	require.NoError(t, sessions.Control(ctx, job.ID, LiteLoginCommand{LiteLoginRef: other, Type: "continue"}))
	require.Len(t, permit.slots, 1)
	require.Empty(t, sessions.Pending())
	_, err = sessions.Desktop(ctx, job.ID, ref)
	require.ErrorIs(t, err, ErrLiteLoginGone)
	event.HandoffID = uuid.NewString()
	require.True(t, sessions.register(ctx, job, dir, event, time.Now(), permit))
	_, err = sessions.Status(ctx, job.ID, ref)
	require.ErrorIs(t, err, ErrLiteLoginGone)
	ref.HandoffID = event.HandoffID
	v3, err := sessions.Desktop(ctx, job.ID, ref)
	require.NoError(t, err)
	defer v3.Close()
	sessions.remove(LiteLogin{ID: job.ID, Attempt: 2})
	require.NoError(t, v3.Context.Err())
	valid = false
	sessions.CancelInactive(ctx, job.ID)
	require.ErrorIs(t, v3.Context.Err(), context.Canceled)
	require.Empty(t, sessions.Pending())
}

func TestLiteLoginCancellation(t *testing.T) {
	sessions := NewLiteLoginSessions()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var validation error
	release := sessions.track(17, 1, cancel, func(context.Context) error { return validation })
	sessions.CancelInactive(context.Background(), 17)
	require.NoError(t, ctx.Err(), "有效的新登录不能被迟到的取消信号中止")
	validation = errors.New("database unavailable")
	sessions.CancelInactive(context.Background(), 17)
	require.NoError(t, ctx.Err(), "读取失败不能当作用户取消")
	validation = ErrLiteLoginChanged
	sessions.CancelInactive(context.Background(), 17)
	require.ErrorIs(t, ctx.Err(), context.Canceled)

	next, cancelNext := context.WithCancel(context.Background())
	defer cancelNext()
	releaseNext := sessions.track(17, 2, cancelNext, func(context.Context) error { return ErrLiteLoginChanged })
	defer releaseNext()
	release()
	sessions.CancelInactive(context.Background(), 17)
	require.ErrorIs(t, next.Err(), context.Canceled, "旧任务退出不能删除新任务的取消入口")
	sessions.CancelInactive(context.Background(), 999)
	(*LiteLoginSessions)(nil).CancelInactive(context.Background(), 17)
}

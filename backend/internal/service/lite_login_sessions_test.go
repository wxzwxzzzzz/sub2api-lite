package service

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestLiteLoginHandoff(t *testing.T) {
	const frame = `{"image":"sample","reason":"phone_verification_required","expires_at":123}`
	var requests int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		require.Equal(t, "Bearer private-capability", r.Header.Get("Authorization"))
		if r.Method == http.MethodPost {
			require.Equal(t, "/input", r.URL.Path)
			w.WriteHeader(http.StatusNoContent)
			return
		}
		require.Equal(t, "/frame", r.URL.Path)
		_, _ = w.Write([]byte(frame))
	}))
	defer server.Close()
	address, err := url.Parse(server.URL)
	require.NoError(t, err)
	port, err := strconv.Atoi(address.Port())
	require.NoError(t, err)
	sessions := NewLiteLoginSessions()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	valid := true
	sessions.register(17, &liteLoginSession{ctx: ctx, port: port, token: "private-capability", validate: func(context.Context) error {
		if !valid {
			return ErrLiteLoginChanged
		}
		return nil
	}})
	data, status, err := sessions.Forward(ctx, 17, nil)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, status)
	require.Equal(t, frame, string(data))
	_, status, err = sessions.Forward(ctx, 17, []byte(`{"type":"text","text":"123456"}`))
	require.NoError(t, err)
	require.Equal(t, http.StatusNoContent, status)
	valid = false
	_, status, err = sessions.Forward(ctx, 17, nil)
	require.ErrorIs(t, err, ErrLiteLoginGone)
	require.Equal(t, http.StatusGone, status)
	require.Equal(t, 2, requests, "an old attempt must never reach the browser")
	valid = true
	cancel()
	_, _, err = sessions.Forward(context.Background(), 17, nil)
	require.ErrorIs(t, err, ErrLiteLoginGone)
	sessions.remove(17)
	_, _, err = sessions.Forward(context.Background(), 17, nil)
	require.True(t, errors.Is(err, ErrLiteLoginGone))
}

func TestLiteLoginCancellation(t *testing.T) {
	sessions := NewLiteLoginSessions()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var validation error
	release := sessions.track(17, cancel, func(context.Context) error { return validation })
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
	releaseNext := sessions.track(17, cancelNext, func(context.Context) error { return ErrLiteLoginChanged })
	defer releaseNext()
	release()
	sessions.CancelInactive(context.Background(), 17)
	require.ErrorIs(t, next.Err(), context.Canceled, "旧任务退出不能删除新任务的取消入口")
	sessions.CancelInactive(context.Background(), 999)
	(*LiteLoginSessions)(nil).CancelInactive(context.Background(), 17)
}

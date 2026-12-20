package handler

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

type accountLoginTestCipher struct{}

func (accountLoginTestCipher) Encrypt(string) (string, error) { return "encrypted-material", nil }
func (accountLoginTestCipher) Decrypt(string) (string, error) { return "", nil }

func TestPrepareAccountLogin(t *testing.T) {
	h := &WorkspaceHandler{cipher: accountLoginTestCipher{}}
	data, err := h.prepareAccountLogin(map[string]any{
		"account_id": float64(7), "content": "owner@example.invalid----private-password----",
		"items": []any{map[string]any{"sealed": "forged"}},
	})
	require.NoError(t, err)
	require.Equal(t, float64(7), data["account_id"])
	items, ok := data["items"].([]map[string]string)
	require.True(t, ok)
	require.Len(t, items, 1)
	require.Equal(t, "owner@example.invalid", items[0]["email"])
	require.Equal(t, "encrypted-material", items[0]["sealed"])
	raw, err := json.Marshal(data)
	require.NoError(t, err)
	require.NotContains(t, string(raw), "private-password")
	require.NotContains(t, string(raw), "forged")

	data, err = h.prepareAccountLogin(map[string]any{"account_id": float64(7), "items": items})
	require.NoError(t, err)
	require.Equal(t, map[string]any{"account_id": float64(7)}, data)
	for _, content := range []string{"invalid", "one@example.invalid----one----\ntwo@example.invalid----two----"} {
		_, err = h.prepareAccountLogin(map[string]any{"account_id": float64(7), "content": content})
		require.Error(t, err)
	}
}

func TestPrepareNewAccountLogin(t *testing.T) {
	h := &WorkspaceHandler{cipher: accountLoginTestCipher{}}
	data, err := h.prepareNewAccountLogin(map[string]any{
		"name": "  新账号  ", "content": "new@example.invalid----private-password----",
		"items": []any{map[string]any{"sealed": "forged"}}, "account_id": float64(7),
	})
	require.NoError(t, err)
	require.Equal(t, "新账号", data["name"])
	require.NotContains(t, data, "account_id")
	items, ok := data["items"].([]map[string]string)
	require.True(t, ok)
	require.Len(t, items, 1)
	require.Equal(t, "encrypted-material", items[0]["sealed"])
	raw, err := json.Marshal(data)
	require.NoError(t, err)
	require.NotContains(t, string(raw), "private-password")
	require.NotContains(t, string(raw), "forged")
	for _, content := range []string{"", "invalid", "one@example.invalid----one----\ntwo@example.invalid----two----"} {
		_, err = h.prepareNewAccountLogin(map[string]any{"content": content})
		require.Error(t, err)
	}
}

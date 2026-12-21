package admin

import (
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

// A backup describes accounts, so a token rotation or a rename alone should
// not create a second row. Keep secrets out of the per-import lookup keys.
type dataImportIdentity struct {
	accountID string
	userID    string
	email     string
	keys      []string
}

func dataAccountIdentity(kind string, credentials map[string]any) dataImportIdentity {
	get := func(key string) string { return codexCredentialString(credentials, key) }
	switch kind {
	case service.AccountTypeAPIKey:
		key := get("api_key")
		if key == "" {
			return dataImportIdentity{}
		}
		account := service.Account{Platform: service.PlatformOpenAI, Type: kind, Credentials: credentials}
		base := strings.TrimRight(account.GetOpenAIBaseURL(), "/")
		base = strings.TrimSuffix(base, "/v1")
		return dataImportIdentity{keys: []string{"apikey:" + codexCompositeIdentityKey(base, codexTokenFingerprint(key))}}
	case service.AccountTypeOAuth:
		identity := codexImportAccount{
			AccountID: get("chatgpt_account_id"),
			UserID:    get("chatgpt_user_id"),
			Email:     get("email"),
		}
		// Older backups sometimes have the IDs only in the token. Read them
		// for matching without changing the saved credentials or their expiry.
		for _, key := range []string{"id_token", "access_token"} {
			if token := get(key); token != "" && (identity.AccountID == "" || identity.UserID == "") {
				_ = enrichCodexImportAccountFromJWT(&identity, token, false, time.Time{})
			}
		}
		keys := buildCodexStoredIdentityKeys(identity.AccountID, identity.UserID, identity.Email, get("access_token"))
		for _, key := range []string{"refresh_token", "id_token", "token", "agent_runtime_id"} {
			if value := get(key); value != "" {
				keys = append(keys, key+":"+codexTokenFingerprint(value))
			}
		}
		return dataImportIdentity{accountID: identity.AccountID, userID: identity.UserID, email: identity.Email, keys: keys}
	default:
		return dataImportIdentity{}
	}
}

// One workspace key can belong to several team members. Keep every candidate
// and never let a shared key override conflicting workspace or member IDs.
type dataImportIndex map[string][]dataImportIdentity

func (index dataImportIndex) add(identity dataImportIdentity) {
	for _, key := range identity.keys {
		index[key] = append(index[key], identity)
	}
}

func (index dataImportIndex) contains(identity dataImportIdentity) bool {
	for _, key := range identity.keys {
		for _, other := range index[key] {
			if identity.accountID != "" && other.accountID != "" && identity.accountID != other.accountID {
				continue
			}
			if identity.userID != "" && other.userID != "" {
				if identity.userID != other.userID {
					continue
				}
			} else if identity.email != "" && other.email != "" && !strings.EqualFold(identity.email, other.email) {
				continue
			}
			return true
		}
	}
	return false
}

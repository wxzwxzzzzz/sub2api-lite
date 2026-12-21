package service

import (
	"context"
	"crypto/sha256"
	"regexp"
	"slices"
	"strings"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

type poolLoadReader interface {
	ReadPoolLoads(context.Context, []int64) (map[int64]*AccountLoadInfo, error)
}

const maxPreviewAccounts = 1000

var previewModelName = regexp.MustCompile(`^[a-zA-Z0-9/._:-]{1,100}$`)

// The preview receives a proposed list, never an instruction to mutate membership.
type PoolPreviewInput struct {
	Template     string  `json:"template"`
	Revision     int64   `json:"revision"`
	Members      []int64 `json:"members"`
	Model        string  `json:"model"`
	MinimumReady int     `json:"minimum_ready"`
}

type PoolPreviewMember struct {
	ID               int64   `json:"id"`
	Action           string  `json:"action"`
	Reason           string  `json:"reason"`
	ConflictPools    []int64 `json:"conflict_pools,omitempty"`
	DuplicateOf      int64   `json:"duplicate_of,omitempty"`
	Load             *int    `json:"load"`
	Waiting          *int    `json:"waiting"`
	Limit            int     `json:"limit"`
	LocalBindings    *int    `json:"local_bindings"`
	RecentTurns      int     `json:"recent_turns"`
	RecentKnownReads int     `json:"recent_known_reads"`
	RecentReads      int64   `json:"recent_reads"`
	RecentUse        bool    `json:"recent_use"`
	Recovering       bool    `json:"recovering"`
	LowReserve       bool    `json:"low_reserve"`
	ExitRisk         string  `json:"exit_risk,omitempty"`
}

type PoolPreview struct {
	Observed       *LitePoolStats      `json:"observed"`
	Members        []PoolPreviewMember `json:"members"`
	Repeated       []int64             `json:"repeated"`
	Following      []int64             `json:"following"`
	ReadyBefore    int                 `json:"ready_before"`
	ReadyAfter     int                 `json:"ready_after"`
	ReadyAdditions int                 `json:"ready_additions"`
	RemainingReady int                 `json:"remaining_ready"`
	BelowFloor     bool                `json:"below_floor"`
	NeedsReview    bool                `json:"needs_review"`
	InFlight       int                 `json:"in_flight"`
	Waiting        int                 `json:"waiting"`
	LoadKnown      bool                `json:"load_known"`
	FullPool       bool                `json:"full_pool"`
	TrialBatch     int                 `json:"trial_batch"`
	MinNewSessions int                 `json:"min_new_sessions"`
}

// Response ownership is local plus Redis. Only give the operator the process-local
// lower bound. Zero does not certify an account safe to remove.
func (s *OpenAIGatewayService) localPoolBindings(group int64, now time.Time) map[int64]int {
	store, ok := s.getOpenAIWSStateStore().(*defaultOpenAIWSStateStore)
	if !ok {
		return nil
	}
	counts := make(map[int64]int)
	prefix := openAIWSResponseAccountMapKey(group, "")
	if !store.responseToAccountMu.TryRLock() {
		return nil
	}
	defer store.responseToAccountMu.RUnlock()
	if len(store.responseToAccount) > 10000 {
		return nil
	}
	for key, binding := range store.responseToAccount {
		if strings.HasPrefix(key, prefix) && now.Before(binding.expiresAt) {
			counts[binding.accountID]++
		}
	}
	return counts
}

func poolIdentity(a *Account, byID map[int64]*Account) ([32]byte, bool) {
	if a.IsShadow() {
		a = byID[*a.ParentAccountID]
	}
	if a == nil {
		return [32]byte{}, false
	}
	id := a.GetChatGPTAccountID()
	if a.IsOpenAIApiKey() {
		id = a.GetOpenAIApiKey()
	} else if id == "" {
		id = strings.ToLower(strings.TrimSpace(a.GetCredential("email")))
	}
	if id == "" {
		return [32]byte{}, false
	}
	// Compared only for this preview. Never retain or send identifiers or digests.
	return sha256.Sum256([]byte(a.Type + "\x00" + id)), true
}

// The live checks can clear expired entries, touch retry state or wake workers.
// A preview must not mutate those records, even when a cooldown just ended.
func (s *OpenAIGatewayService) previewBlocked(a *Account, model string, now time.Time) bool {
	if until, ok := s.openaiAccountRuntimeBlockUntil.Load(a.ID); ok {
		if expiry, valid := until.(time.Time); valid && now.Before(expiry) {
			return true
		}
	}
	if key, ok := openAIProxyStreamCircuitKeyForAccount(a); ok {
		circuit := s.getOpenAIProxyStreamCircuit()
		if circuit != nil && !circuit.settings.disabled {
			circuit.mu.Lock()
			entry, exists := circuit.entries[key]
			blocked := exists && now.Before(entry.blockedUntil)
			circuit.mu.Unlock()
			if blocked {
				return true
			}
		}
	}
	canonical := canonicalOpenAIAccountSchedulingModel(a, model)
	key, ok := openAIAccountModelTransientKey(a.ID, openAIAccountModelTransientModel(canonical))
	if !ok {
		return false
	}
	state := s.getOpenAIAccountModelTransientState()
	state.mu.Lock()
	entry := state.entries[key]
	state.mu.Unlock()
	return now.Before(entry.blockUntil)
}

func (s *OpenAIGatewayService) previewEligibility(ctx context.Context, candidate automaticConcurrencyCandidate, byID map[int64]*Account, model string, now time.Time) string {
	a := candidate.Account
	overview, _ := accountAvailabilityAt(a, now)
	switch {
	case !a.IsActive():
		return "inactive"
	case !a.Schedulable:
		return "paused"
	case a.SchedulePausedAt(now):
		return "schedule"
	case a.ExpiresAt != nil && !now.Before(*a.ExpiresAt):
		return "expired"
	case !parentHealthyForShadow(a, func(id int64) *Account { return byID[id] }):
		return "parent"
	case a.IsOpenAIApiKey() && a.GetOpenAIApiKey() == "":
		return "authorization"
	case a.IsOpenAIOAuth() && !a.IsShadow() && !a.IsOpenAIAgentIdentity() && (a.GetOpenAIAccessToken() == "" || a.IsOpenAITokenExpired()):
		return "authorization"
	case candidate.exhausted || overview.FiveFull || overview.SevenFull || a.IsQuotaExceeded():
		return "quota"
	case overview.Category == "unconfirmed":
		return "unconfirmed"
	case overview.Category != "available":
		return "cooldown"
	case a.ProxyID != nil && (!ValidLiteProxy(a.Proxy) || a.Proxy.ID != *a.ProxyID):
		return "proxy"
	case a.LiteProxyChoice() > 0 && (a.ProxyID == nil || *a.ProxyID != a.LiteProxyChoice()):
		return "proxy"
	case !a.IsSchedulableForModelWithContext(ctx, model):
		return "cooldown"
	case s.previewBlocked(a, model, now):
		return "runtime"
	case !a.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityChatCompletions):
		return "capability"
	case model != "" && !openAISchedulingModelSupported(ctx, a, model, false):
		return "model"
	}
	if paused, _ := evaluateOpenAIQuotaAutoPause(ctx, a, func(int64) {}); paused {
		return "quota"
	}
	return "ready"
}

func (s *OpenAIGatewayService) PreviewPool(ctx context.Context, channels *LiteChannelList, ch LiteChannel, in PoolPreviewInput) (*PoolPreview, error) {
	if in.Revision != ch.Revision {
		return nil, ErrLiteChannelChanged
	}
	model := strings.TrimSpace(in.Model)
	if in.Template == "" {
		in.Template = s.PoolObservationConfig(ch.ID).Template
	}
	if in.Template != "stable" && in.Template != "rotation" {
		return nil, infraerrors.BadRequest("INVALID_POOL_TEMPLATE", "请选择稳定池或换号池")
	}
	if in.Members == nil || len(in.Members) > maxPreviewAccounts || in.MinimumReady < 1 || in.MinimumReady > maxPreviewAccounts ||
		(model != "" && !previewModelName.MatchString(model)) {
		return nil, infraerrors.BadRequest("INVALID_POOL_PREVIEW", "请核对模型、名单与可用下限")
	}
	if !(GroupModelAllowlist{Enabled: len(ch.Models) > 0, Models: ch.Models}).Allows(model) {
		return nil, infraerrors.BadRequest("POOL_MODEL_DENIED", "该模型不在渠道白名单内")
	}
	ids := make([]int64, 0, len(channels.Accounts))
	for _, a := range channels.Accounts {
		ids = append(ids, a.ID)
	}
	if len(ids) > maxPreviewAccounts {
		return nil, infraerrors.BadRequest("POOL_PREVIEW_LIMIT", "本地预览最多支持 1000 个账号")
	}
	accounts, err := s.accountRepo.GetByIDs(ctx, ids)
	if err != nil {
		return nil, err
	}
	byID := make(map[int64]*Account, len(accounts))
	for _, a := range accounts {
		if a != nil && a.Platform == PlatformOpenAI {
			byID[a.ID] = a
		}
	}
	out := &PoolPreview{Members: []PoolPreviewMember{}, Repeated: []int64{}, Following: []int64{}, FullPool: ch.AllAccounts}
	current, wanted := make(map[int64]bool), make(map[int64]bool)
	all := slices.Clone(ch.AccountIDs)
	for _, id := range all {
		if byID[id] == nil || !byID[id].matchesSchedulingGroup(&ch.ID) {
			return nil, ErrLiteChannelChanged
		}
		current[id] = true
	}
	for _, id := range in.Members {
		if byID[id] == nil {
			return nil, ErrLiteChannelAccounts
		}
		if wanted[id] {
			out.Repeated = append(out.Repeated, id)
			continue
		}
		wanted[id] = true
		if !current[id] {
			all = append(all, id)
		}
	}
	others := make(map[int64][]int64)
	for _, other := range channels.Items {
		if other.ID == ch.ID {
			continue
		}
		if other.AllAccounts {
			out.Following = append(out.Following, other.ID)
			continue
		}
		for _, id := range other.AccountIDs {
			others[id] = append(others[id], other.ID)
		}
	}
	var loads map[int64]*AccountLoadInfo
	if s.concurrencyService != nil {
		if reader, ok := s.concurrencyService.cache.(poolLoadReader); ok {
			readCtx, cancel := context.WithTimeout(ctx, accountLoadBatchFetchTimeout)
			loads, err = reader.ReadPoolLoads(readCtx, all)
			cancel()
		}
	}
	out.LoadKnown = err == nil && len(loads) == len(all)
	now := time.Now()
	bindings := s.localPoolBindings(ch.ID, now)
	out.Observed = s.poolStatsSnapshot(ch.ID)
	history := s.recentPoolActivity(ch.ID, now)
	ctx = s.withOpenAIQuotaAutoPauseContext(ctx)
	// Check comparable identities against other pools and retained members before additions.
	identities := make(map[[32]byte]int64)
	for _, id := range ids {
		if byID[id] != nil && len(others[id]) > 0 {
			if identity, ok := poolIdentity(byID[id], byID); ok {
				identities[identity] = id
			}
		}
	}
	for _, id := range all {
		a := byID[id]
		member := PoolPreviewMember{ID: id, Action: "keep", Limit: a.ConcurrencyLimit(), ConflictPools: others[id]}
		if !current[id] {
			member.Action = "add"
		} else if !wanted[id] {
			member.Action = "exit"
		}
		if bindings != nil {
			n := bindings[id]
			member.LocalBindings = &n
		}
		if recent, ok := history[id]; ok {
			member.RecentTurns = recent.turns
			member.RecentKnownReads = recent.knownReads
			member.RecentReads = recent.cached
		}
		candidate := automaticCandidateAt(a, now)
		member.Recovering = candidate.recovering
		member.LowReserve = candidate.lowReserve
		member.RecentUse = a.LastUsedAt != nil && a.LastUsedAt.After(now.Add(-10*time.Minute))
		member.Reason = s.previewEligibility(ctx, candidate, byID, model, now)
		if load := loads[id]; load != nil && err == nil {
			member.Load, member.Waiting = &load.CurrentConcurrency, &load.WaitingCount
			if current[id] {
				out.InFlight += load.CurrentConcurrency
				out.Waiting += load.WaitingCount
			}
			if member.Reason == "ready" && member.Limit > 0 && load.CurrentConcurrency >= member.Limit {
				member.Reason = "full"
			}
			if member.Reason == "ready" && load.WaitingCount > 0 {
				member.Reason = "waiting"
			}
		} else if member.Reason == "ready" {
			member.Reason = "unknown_load"
		}
		if !ch.Enabled {
			member.Reason = "disabled"
		}
		if current[id] && member.Reason == "ready" {
			out.ReadyBefore++
		}
		if wanted[id] {
			if identity, ok := poolIdentity(a, byID); ok {
				if other := identities[identity]; other > 0 && other != id {
					member.DuplicateOf = other
				} else {
					identities[identity] = id
				}
			}
			conflict := len(member.ConflictPools) > 0 || member.DuplicateOf > 0
			// A replacement still under observation or shared with another
			// designated pool does not count as independent new capacity.
			uncertain := conflict || member.Recovering || member.LowReserve
			out.NeedsReview = out.NeedsReview || uncertain
			if member.Reason == "ready" && (current[id] || !uncertain) {
				out.ReadyAfter++
				if current[id] {
					out.RemainingReady++
				} else {
					out.ReadyAdditions++
				}
			}
		} else {
			switch {
			case member.Load == nil || member.Waiting == nil:
				member.ExitRisk = "unknown_load"
			case *member.Load > 0 || *member.Waiting > 0:
				member.ExitRisk = "busy"
			case member.LocalBindings == nil:
				member.ExitRisk = "unknown_bindings"
			case *member.LocalBindings > 0:
				member.ExitRisk = "bound"
			case member.RecentUse || member.RecentTurns > 0:
				member.ExitRisk = "recent"
			default:
				member.ExitRisk = "verify"
			}
			out.NeedsReview = true
		}
		out.Members = append(out.Members, member)
	}
	// Stable pools must retain sufficient existing members. A rotation can
	// include qualified replacements, provided they are added before exits.
	out.BelowFloor = out.ReadyAfter < in.MinimumReady || (in.Template == "stable" && out.RemainingReady < in.MinimumReady)
	out.TrialBatch = min(5, out.ReadyAdditions)
	// The established-pool scenario requires mature capacity to remain online.
	if out.RemainingReady > 0 {
		out.MinNewSessions = out.TrialBatch * 10
	} else if out.ReadyBefore > 0 || out.TrialBatch < 3 {
		out.TrialBatch = 0
	}
	out.NeedsReview = out.NeedsReview || out.BelowFloor || out.FullPool || len(out.Repeated) > 0 || !out.LoadKnown
	return out, nil
}

type poolRecentActivity struct {
	turns      int
	knownReads int
	cached     int64
}

func (s *OpenAIGatewayService) recentPoolActivity(group int64, now time.Time) map[int64]poolRecentActivity {
	p := s.poolObserver.get(group)
	if p == nil {
		return nil
	}
	p.mu.RLock()
	samples := slices.Clone(p.samples)
	p.mu.RUnlock()
	byAccount := make(map[int64]poolRecentActivity)
	for _, row := range samples {
		if now.Sub(row.At) > 10*time.Minute || row.Outcome != "success" {
			continue
		}
		info := byAccount[row.Actual]
		info.turns++
		if row.Cached != nil {
			info.knownReads++
			info.cached += int64(*row.Cached)
		}
		byAccount[row.Actual] = info
	}
	return byAccount
}

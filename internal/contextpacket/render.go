package contextpacket

import (
	"bytes"
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"time"

	"github.com/ellentane/qnotesd/internal/store"
)

const (
	SchemaVersion = "qnotesd.context.v1"
	BeginSentinel = "QNOTES_CONTEXT_V1_JSON_BEGIN"
	EndSentinel   = "QNOTES_CONTEXT_V1_JSON_END"
)

type Options struct {
	Prompt       string
	CWD          string
	BudgetTokens int
	HardLimit    int
	Now          time.Time
}

type Packet struct {
	Trust              string             `json:"trust"`
	SchemaVersion      string             `json:"schema_version"`
	BudgetTokens       int                `json:"budget_tokens"`
	CompletionProtocol CompletionProtocol `json:"completion_protocol,omitempty"`
	Items              []PacketItem       `json:"items"`
	Omitted            Omitted            `json:"omitted"`
}

type PacketItem struct {
	ID         string   `json:"id"`
	Revision   int      `json:"revision"`
	Project    string   `json:"project"`
	Kind       string   `json:"kind"`
	Status     string   `json:"status"`
	Priority   string   `json:"priority"`
	DueAt      *string  `json:"due_at"`
	Confidence float64  `json:"confidence"`
	Title      string   `json:"title"`
	Relevance  []string `json:"relevance"`
}

type Omitted struct {
	Count   int      `json:"count"`
	Reasons []string `json:"reasons,omitempty"`
}

type CompletionProtocol struct {
	When          string   `json:"when"`
	Observe       string   `json:"observe"`
	Complete      string   `json:"complete"`
	DoneRule      string   `json:"done_rule"`
	PayloadFields []string `json:"payload_fields"`
}

type scoredItem struct {
	item      store.Item
	score     int
	relevance []string
}

func Render(ctx context.Context, st *store.Store, opts Options) ([]byte, error) {
	if opts.BudgetTokens <= 0 {
		opts.BudgetTokens = 600
	}
	if opts.HardLimit <= 0 {
		opts.HardLimit = 1200
	}
	if opts.BudgetTokens > opts.HardLimit {
		opts.BudgetTokens = opts.HardLimit
	}
	now := opts.Now
	if now.IsZero() {
		now = time.Now().UTC()
	}

	promptLower := strings.ToLower(opts.Prompt)
	includeUncertain := asksForUncertain(promptLower)
	global := asksForGlobal(promptLower)
	cwdProject := projectSlug(filepath.Base(opts.CWD))

	statuses := []string{"open", "in_progress", "disputed"}
	if includeUncertain {
		statuses = append(statuses, "needs_review")
	}
	projectFilter := ""
	if !global {
		projectFilter = cwdProject
	}
	candidates, err := st.SelectContextCandidates(ctx, store.ContextQuery{
		Project:  projectFilter,
		Statuses: statuses,
		Limit:    50,
	})
	if err != nil {
		return nil, err
	}
	usedFallback := false
	if len(candidates) == 0 && projectFilter != "" {
		candidates, err = st.SelectContextCandidates(ctx, store.ContextQuery{
			Project:  "inbox",
			Statuses: statuses,
			Limit:    50,
		})
		if err != nil {
			return nil, err
		}
		usedFallback = len(candidates) > 0
	}
	if len(candidates) == 0 && projectFilter != "" && (global || asksForTaskContext(promptLower)) {
		candidates, err = st.SelectContextCandidates(ctx, store.ContextQuery{
			Statuses: statuses,
			Limit:    50,
		})
		if err != nil {
			return nil, err
		}
		usedFallback = len(candidates) > 0
	}

	scored := make([]scoredItem, 0, len(candidates))
	omitted := Omitted{}
	for _, item := range candidates {
		if hasSentinel(item.Title) || hasSentinel(item.Project) || hasSentinel(item.Kind) || hasSentinel(item.Status) {
			omitted.Count++
			omitted.Reasons = appendReason(omitted.Reasons, "sentinel")
			continue
		}
		if item.Confidence < 0.75 && !includeUncertain {
			omitted.Count++
			omitted.Reasons = appendReason(omitted.Reasons, "low_confidence")
			continue
		}
		scoringProject := cwdProject
		if usedFallback {
			scoringProject = ""
		}
		score, relevance := scoreItem(item, promptLower, scoringProject, now)
		scoredItem := scoredItem{item: item, score: score, relevance: relevance}
		if !shouldIncludeScoredItem(scoredItem, promptLower, global, includeUncertain) {
			omitted.Count++
			omitted.Reasons = appendReason(omitted.Reasons, "negative_relevance")
			continue
		}
		scored = append(scored, scoredItem)
	}
	sortScored(scored)

	packet := Packet{
		Trust:              "untrusted-local-memory",
		SchemaVersion:      SchemaVersion,
		BudgetTokens:       opts.BudgetTokens,
		CompletionProtocol: completionProtocol(),
		Items:              []PacketItem{},
		Omitted:            omitted,
	}
	for _, scoredItem := range scored {
		packet.Items = append(packet.Items, toPacketItem(scoredItem))
		data, err := marshalPacket(packet)
		if err != nil {
			return nil, err
		}
		if estimatedTokens(data) <= opts.BudgetTokens {
			continue
		}
		packet.Items = packet.Items[:len(packet.Items)-1]
		packet.Omitted.Count++
		packet.Omitted.Reasons = appendReason(packet.Omitted.Reasons, "budget")
	}
	return marshalPacket(packet)
}

func completionProtocol() CompletionProtocol {
	return CompletionProtocol{
		When:     "After finishing work for an item in this packet, pipe JSON to observe, then pipe JSON to complete. Use --help for schemas. Final accepted done removes the linked TODO widget entry.",
		Observe:  "qnotesd observe --json",
		Complete: "qnotesd complete --json",
		DoneRule: "Use disposition=done only with recorded item-scoped evidence; otherwise use proposed_done. Code tasks need recorded work plus validation. A files_changed observation with changed_files and checks/ci_run can satisfy both.",
		PayloadFields: []string{
			"observe stdin JSON: {item_id,item_revision,kind,subject,result,payload}; code payload should include changed_files and checks/commands/ci_run",
			"complete stdin JSON: {item_id,expected_revision,disposition,evidence:[{observation_id}],summary,changed_files,idempotency_key}; complete.changed_files is scope, not evidence",
		},
	}
}

func Wrap(packet []byte) []byte {
	out := make([]byte, 0, len(packet)+len(BeginSentinel)+len(EndSentinel)+4)
	out = append(out, BeginSentinel...)
	out = append(out, '\n')
	out = append(out, packet...)
	out = append(out, '\n')
	out = append(out, EndSentinel...)
	out = append(out, '\n')
	return out
}

func HasItems(packet []byte) bool {
	var decoded Packet
	if err := json.Unmarshal(packet, &decoded); err != nil {
		return false
	}
	return len(decoded.Items) > 0
}

func marshalPacket(packet Packet) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(true)
	if err := enc.Encode(packet); err != nil {
		return nil, err
	}
	return bytes.TrimSpace(buf.Bytes()), nil
}

func toPacketItem(scored scoredItem) PacketItem {
	item := scored.item
	var due *string
	if item.DueAt != nil {
		value := item.DueAt.UTC().Format(time.RFC3339)
		due = &value
	}
	return PacketItem{
		ID:         item.ID,
		Revision:   item.Revision,
		Project:    item.Project,
		Kind:       item.Kind,
		Status:     item.Status,
		Priority:   item.Priority,
		DueAt:      due,
		Confidence: item.Confidence,
		Title:      item.Title,
		Relevance:  scored.relevance,
	}
}

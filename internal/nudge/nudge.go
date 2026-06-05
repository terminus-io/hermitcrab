// Package nudge implements a background review engine modeled after Hermes Agent's
// Nudge Engine. After every N user turns (default 10), a background agent reviews
// the conversation and decides whether to create/update skills or write to memory.
//
// Design constraints (aligned with Hermes):
//   - Review runs AFTER the response is sent to the user (non-blocking).
//   - The review agent itself has nudging DISABLED to prevent infinite recursion.
//   - Memory review and skill review use independent counters.
//   - Intervals are configurable via env vars.
package nudge

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/terminus-io/hermitcrab/internal/agent"
)

// ---------------------------------------------------------------------------
// Engine
// ---------------------------------------------------------------------------

// Engine manages the nudge counters and triggers reviews.
type Engine struct {
	// Counter state.
	mu             sync.Mutex
	userTurns      int // total user turns this session
	skillIteration int // tool-call iterations this session

	// Intervals — when count % interval == 0, a review is triggered.
	MemoryInterval int // review memory every N user turns
	SkillInterval  int // review skills every N user turns

	// The agent instance used for review.
	agent *agent.Agent
}

// New creates a Nudge Engine with the given intervals and agent instance.
func New(ag *agent.Agent, memoryInterval, skillInterval int) *Engine {
	if memoryInterval <= 0 {
		memoryInterval = 10
	}
	if skillInterval <= 0 {
		skillInterval = 10
	}
	return &Engine{
		agent:          ag,
		MemoryInterval: memoryInterval,
		SkillInterval:  skillInterval,
	}
}

// AfterTurn is called after each user-facing response.
// It increments counters and decides whether to trigger a review.
//
// Parameters:
//   - toolCallCount: number of tool-call iterations the agent made this turn.
//   - userText: the user's message.
//   - assistantReply: the agent's final text response.
//   - toolCalls: descriptions of tool calls made (name + args summary).
//   - recentMemory: the last few messages for memory context (optional).
func (e *Engine) AfterTurn(ctx context.Context, toolCallCount int, userText, assistantReply string, toolCalls []string) {
	e.mu.Lock()
	e.userTurns++
	e.skillIteration += max(toolCallCount, 1) // count at least 1 per turn
	userTurns := e.userTurns
	skillIter := e.skillIteration
	e.mu.Unlock()

	conv := ReviewConversation{
		UserMessage:    userText,
		AssistantReply: assistantReply,
		ToolCalls:      toolCalls,
	}

	// Memory review: triggered every N user turns.
	if userTurns%e.MemoryInterval == 0 {
		slog.Info("nudge: triggering memory review",
			"user_turns", userTurns,
			"interval", e.MemoryInterval,
		)
		go e.runReview(ctx, "memory", conv)
	}

	// Skill review: triggered every N skill iterations.
	if skillIter%e.SkillInterval == 0 {
		slog.Info("nudge: triggering skill review",
			"skill_iterations", skillIter,
			"interval", e.SkillInterval,
		)
		go e.runReview(ctx, "skill", conv)
	}
}

// ---------------------------------------------------------------------------
// Review execution
// ---------------------------------------------------------------------------

const reviewTimeout = 60 * time.Second

func (e *Engine) runReview(ctx context.Context, kind string, conv ReviewConversation) {
	ctx, cancel := context.WithTimeout(ctx, reviewTimeout)
	defer cancel()

	var promptMessage string
	switch kind {
	case "memory":
		// Quick pre-filter: if no tools were used, no memory worth reviewing.
		if len(conv.ToolCalls) == 0 && len(conv.UserMessage) < 100 {
			return
		}
		promptMessage = buildMemoryReviewMessage(conv)
	case "skill":
		// Skill review only when tools were used.
		if len(conv.ToolCalls) == 0 {
			return
		}
		promptMessage = buildSkillReviewMessage(conv)
	}

	slog.Debug("nudge: running review", "kind", kind)
	_, _, _, err := e.agent.RunTurn(ctx, nil, promptMessage)
	if err != nil {
		slog.Warn("nudge: review failed", "kind", kind, "err", err)
		return
	}
	slog.Info("nudge: review complete", "kind", kind)
}

// ---------------------------------------------------------------------------
// Review prompts — separate for memory vs skill
// ---------------------------------------------------------------------------

const memoryReviewPrompt = `You are a memory curator. Review the conversation below and decide if any facts should be saved to persistent memory.

## What belongs in MEMORY:
- [convention] Project conventions, coding standards, tool preferences discovered during the task.
- [tool] Information about available tools, their quirks, or how to use them.
- [pitfall] Mistakes that were made and how to avoid them next time.
- [environment] Facts about the deployment environment, cluster, or infrastructure.

## What belongs in USER:
- [preference] User communication style preferences (concise vs verbose, etc.).
- [habit] User's working habits (uses certain tools, prefers certain approaches).

## What NOT to save:
- Transient information (session-specific, one-off requests).
- Already-known facts (check existing memory first with "read_memory").
- Trivial greetings or small talk.

## Instructions:
1. Use "read_memory" to check what's already known.
2. Use "write_memory" to add new entries. Keep entries concise — one sentence each.
3. If nothing new is worth saving, respond with NOTHING_TO_SAVE.
4. Maximum 5 tool calls.`

const skillReviewPrompt = `You are a skill curator. Review the conversation below and decide if any reusable knowledge should be captured as a Skill.

## When to CREATE a skill:
- The task involved 3 or more tool calls and succeeded.
- The task uncovered a non-obvious workflow (deploying, debugging, setting up).
- The user corrected the agent and that correction is reusable.
- Multiple steps were required that should be documented.

## When to UPDATE a skill:
- An existing skill was used but steps were wrong, missing, or incomplete.
- A new pitfall was discovered that the skill doesn't document.
- An environment-specific issue was found.

## When to DO NOTHING:
- The task was simple or trivial.
- No reusable knowledge was gained.

## Instructions:
1. Use "search_skills" to check if a similar skill already exists.
2. Use "create_skill" for new skills — include full steps with exact commands and pitfalls.
3. Use "update_skill" to add pitfalls or steps to existing skills.
4. If nothing is worth saving, respond with NOTHING_TO_SAVE.
5. Maximum 5 tool calls. Be conservative — only save genuinely reusable workflows.`

// ---------------------------------------------------------------------------
// Review conversation context
// ---------------------------------------------------------------------------

// ReviewConversation holds the context for review.
type ReviewConversation struct {
	UserMessage    string
	AssistantReply string
	ToolCalls      []string // descriptions of tool calls made
}

func buildMemoryReviewMessage(conv ReviewConversation) string {
	var b strings.Builder
	b.WriteString(memoryReviewPrompt)
	b.WriteString("\n\n---\n\n## Conversation to Review\n\n")
	b.WriteString(fmt.Sprintf("**User**: %s\n\n", conv.UserMessage))
	if len(conv.ToolCalls) > 0 {
		b.WriteString("### Tools Used\n")
		for i, tc := range conv.ToolCalls {
			b.WriteString(fmt.Sprintf("%d. %s\n", i+1, tc))
		}
		b.WriteString("\n")
	}
	b.WriteString(fmt.Sprintf("**Agent**: %s\n\n", truncate(conv.AssistantReply, 2000)))
	b.WriteString("---\n\nReview the conversation. Save new facts to memory if warranted, otherwise respond NOTHING_TO_SAVE.")
	return b.String()
}

func buildSkillReviewMessage(conv ReviewConversation) string {
	var b strings.Builder
	b.WriteString(skillReviewPrompt)
	b.WriteString("\n\n---\n\n## Conversation to Review\n\n")
	b.WriteString(fmt.Sprintf("**User**: %s\n\n", conv.UserMessage))
	b.WriteString("### Tools Used\n")
	for i, tc := range conv.ToolCalls {
		b.WriteString(fmt.Sprintf("%d. %s\n", i+1, tc))
	}
	b.WriteString("\n")
	b.WriteString(fmt.Sprintf("**Agent**: %s\n\n", truncate(conv.AssistantReply, 2000)))
	b.WriteString("---\n\nReview the conversation. Create or update a skill if warranted, otherwise respond NOTHING_TO_SAVE.")
	return b.String()
}

func truncate(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	return s[:maxLen] + "\n... (truncated)"
}

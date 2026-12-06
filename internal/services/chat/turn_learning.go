package chat

import (
	"context"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"slimebot/internal/constants"
	"slimebot/internal/domain"
	"slimebot/internal/logging"
	llmsvc "slimebot/internal/services/llm"
	skillsvc "slimebot/internal/services/skill"
)

const maxPendingLearningTurns = 100

type learningTurn struct {
	messageID, requestID string
	goal, answer         string
	seq                  int64
	model                llmsvc.ModelRuntimeConfig
	usedSkill            bool
}

type learningSession struct {
	memoryTurns      []learningTurn
	skillTurns       []learningTurn
	memoryReady      bool
	memoryInterval   int
	hasPreferenceCue bool
	running          bool
	touchedAt        time.Time
	memoryRetryAfter time.Time
}

var durablePreferenceCue = regexp.MustCompile(`(?i)以后|今后|从今往后|我习惯|我更喜欢|我的偏好|更正一下|记住|from now on|going forward|i (always|prefer|usually)|my preference|remember that`)
var proceduralCue = regexp.MustCompile(`(?i)流程|工作流|验证|排查|修复|步骤|workflow|reproduc|procedure|troubleshoot|verif|fix|debug`)

func (s *ChatService) skillAutoLearningEnabled(ctx context.Context) bool {
	if s.skillLearning == nil {
		return false
	}
	raw, err := s.store.GetSetting(ctx, constants.SettingSkillAutoLearning)
	enabled, _ := strconv.ParseBool(raw)
	return err == nil && enabled
}

func (s *ChatService) queueTurnLearning(ctx context.Context, state *chatTurnState, assistant *domain.Message) {
	store, supported := s.store.(domain.ChatLearningStore)
	goal := strings.TrimSpace(state.userContent)
	answer := strings.TrimSpace(StripContentMarkers(assistant.Content))
	if !supported || s.providerFactory == nil || !isLearningSession(state.session) || goal == "" || answer == "" {
		return
	}
	sessionID := state.session.ID
	learnSkill := s.skillAutoLearningEnabled(ctx) && !explicitSkillLearningRequest(goal) &&
		!negatedSkillAction.MatchString(goal) && !doNotRemember.MatchString(goal)
	memoryInterval := 0
	if s.memory != nil {
		if cfg, err := s.memory.Config(ctx); err == nil && cfg.Enabled {
			memoryInterval = cfg.NudgeInterval
		}
	}
	turn := learningTurn{
		messageID: assistant.ID, requestID: assistant.RequestID, seq: assistant.Seq,
		goal: goal, answer: answer,
		model: state.modelConfig, usedSkill: len(state.activatedSkillIDs) > 0,
	}
	s.learningMu.Lock()
	defer s.learningMu.Unlock()
	current := s.learningSessions[sessionID]
	if current == nil {
		if memoryInterval == 0 && !learnSkill {
			return
		}
		if len(s.learningSessions) >= 1024 {
			var oldestID string
			for id, pending := range s.learningSessions {
				if !pending.running && (oldestID == "" || pending.touchedAt.Before(s.learningSessions[oldestID].touchedAt)) {
					oldestID = id
				}
			}
			if oldestID == "" {
				return
			}
			delete(s.learningSessions, oldestID)
		}
		current = &learningSession{}
		s.learningSessions[sessionID] = current
	}
	current.touchedAt = time.Now()
	current.addMemoryTurn(turn, memoryInterval)
	if learnSkill {
		current.skillTurns = appendLearningTurn(current.skillTurns, turn)
	}
	if !current.running && (current.memoryReady || len(current.skillTurns) > 0) {
		runtime := s.backgrounds()
		current.running = runtime.start(func() { s.runTurnLearning(runtime.ctx, store, sessionID, current) })
	}
}

func (current *learningSession) addMemoryTurn(turn learningTurn, interval int) {
	current.memoryInterval = interval
	if interval == 0 {
		current.memoryTurns = nil
		current.memoryReady = false
		current.hasPreferenceCue = false
		current.memoryRetryAfter = time.Time{}
		return
	}
	current.memoryTurns = appendLearningTurn(current.memoryTurns, turn)
	current.hasPreferenceCue = current.hasPreferenceCue || durablePreferenceCue.MatchString(turn.goal)
	if !time.Now().Before(current.memoryRetryAfter) {
		current.memoryReady = current.memoryReady || len(current.memoryTurns) >= interval || current.hasPreferenceCue
	}
}

// ForgetTurnLearning drops queued text for a deleted session.
func (s *ChatService) ForgetTurnLearning(sessionID string) {
	s.learningMu.Lock()
	defer s.learningMu.Unlock()
	if current := s.learningSessions[sessionID]; current != nil {
		current.memoryTurns = nil
		current.skillTurns = nil
		delete(s.learningSessions, sessionID)
	}
}

func appendLearningTurn(turns []learningTurn, turn learningTurn) []learningTurn {
	if len(turns) == maxPendingLearningTurns {
		copy(turns, turns[1:])
		turns = turns[:len(turns)-1]
	}
	return append(turns, turn)
}

func (s *ChatService) runTurnLearning(ctx context.Context, store domain.ChatLearningStore, sessionID string, current *learningSession) {
	stopped := false
	defer func() {
		if !stopped {
			s.learningMu.Lock()
			current.running = false
			s.learningMu.Unlock()
		}
	}()
	for ctx.Err() == nil {
		s.learningMu.Lock()
		var memoryTurns []learningTurn
		if current.memoryReady {
			memoryTurns, current.memoryTurns = current.memoryTurns, nil
			current.memoryReady = false
			current.hasPreferenceCue = false
		}
		var skillTurn learningTurn
		if len(current.skillTurns) > 0 {
			skillTurn = current.skillTurns[0]
			current.skillTurns[0] = learningTurn{}
			current.skillTurns = current.skillTurns[1:]
		}
		if len(memoryTurns) == 0 && skillTurn.messageID == "" {
			current.running = false
			stopped = true
			s.learningMu.Unlock()
			return
		}
		s.learningMu.Unlock()

		select {
		case s.learningSlots <- struct{}{}:
		case <-ctx.Done():
			return
		}
		if len(memoryTurns) > 0 {
			if retry := s.reviewMemoryTurns(ctx, store, sessionID, memoryTurns); len(retry) > 0 {
				cfg, err := s.memory.Config(ctx)
				s.learningMu.Lock()
				if s.learningSessions[sessionID] == current && current.memoryInterval > 0 &&
					ctx.Err() == nil && (err != nil || cfg.Enabled && cfg.NudgeInterval > 0) {
					pending := append(retry, current.memoryTurns...)
					current.memoryTurns = pending[max(0, len(pending)-maxPendingLearningTurns):]
					for _, turn := range retry {
						current.hasPreferenceCue = current.hasPreferenceCue || durablePreferenceCue.MatchString(turn.goal)
					}
					current.memoryRetryAfter = time.Now().Add(30 * time.Second)
					current.memoryReady = false
				}
				s.learningMu.Unlock()
			}
		}
		if skillTurn.messageID != "" {
			s.reviewSkillTurn(ctx, store, sessionID, skillTurn)
		}
		<-s.learningSlots
	}
}

type skillLearnedEvent struct {
	Type      string `json:"type"`
	SessionID string `json:"sessionId"`
	MessageID string `json:"messageId"`
	TurnID    string `json:"turnId,omitempty"`
	domain.SkillLearningActivity
}

func skillLearnedEventFor(sessionID, messageID, turnID string, activity domain.SkillLearningActivity) skillLearnedEvent {
	return skillLearnedEvent{Type: "skill_learned", SessionID: sessionID, MessageID: messageID, TurnID: turnID, SkillLearningActivity: activity}
}

func (s *ChatService) reviewSkillTurn(ctx context.Context, store domain.ChatLearningStore, sessionID string, turn learningTurn) {
	ctx, cancel := context.WithTimeout(llmsvc.WithPrivacyScope(ctx, sessionID, turn.requestID, "skill_learning"), 2*time.Minute)
	defer cancel()
	canWrite := func() bool {
		if ctx.Err() != nil || !s.skillAutoLearningEnabled(ctx) {
			return false
		}
		exists, err := store.HasLearningSource(ctx, sessionID, turn.messageID)
		return err == nil && exists
	}
	if !canWrite() {
		return
	}
	records, err := s.store.ListSessionToolCallRecordsByAssistantMessageIDs(ctx, sessionID, []string{turn.messageID})
	if err != nil {
		logging.Warn("auto_skill_read_failed", "session", sessionID, "err", err)
		return
	}
	records, plausible := skillReviewEvidence(turn, records)
	if !plausible {
		return
	}
	var recentGoals []string
	if messages, err := s.store.ListRecentSessionMessages(ctx, sessionID, 12); err == nil {
		for _, message := range messages {
			if message.Seq < turn.seq && message.Role == "user" && strings.TrimSpace(message.Content) != turn.goal {
				recentGoals = append(recentGoals, message.Content)
			}
		}
	}
	activity, err := s.skillLearning.LearnAutomatically(ctx, skillsvc.LearningInput{
		SessionID: sessionID, RequestID: turn.requestID, Model: turn.model, UserContent: turn.goal,
		FinalResponse: turn.answer, ToolCalls: records, RecentGoals: recentGoals,
	}, canWrite)
	if err != nil {
		logging.Warn("auto_skill_learning_failed", "session", sessionID, "err", err)
		return
	}
	if activity == nil {
		return
	}
	s.invalidateSkillActivation(activity.SkillID)
	// The model deadline may have elapsed just after the file was committed.
	persistCtx, cancelPersist := context.WithTimeout(context.WithoutCancel(ctx), turnFinalizeTimeout)
	defer cancelPersist()
	if saved, err := store.SaveSkillLearning(persistCtx, sessionID, turn.messageID, *activity); err != nil {
		logging.Warn("auto_skill_notice_failed", "session", sessionID, "err", err)
	} else if saved {
		s.backgrounds().publish(sessionID, skillLearnedEventFor(sessionID, turn.messageID, turn.requestID, *activity))
	}
}

func skillReviewEvidence(turn learningTurn, records []domain.ToolCallRecord) ([]domain.ToolCallRecord, bool) {
	var evidence []domain.ToolCallRecord
	completed := 0
	for _, record := range records {
		if record.ParentToolCallID != "" || record.ToolName == constants.MemoryToolName {
			continue
		}
		switch record.Status {
		case constants.ToolCallStatusCompleted:
			completed++
		case constants.ToolCallStatusError:
		default:
			continue
		}
		evidence = append(evidence, record)
	}
	plausible := completed > 0 && (len(evidence) > 1 || turn.usedSkill || proceduralCue.MatchString(turn.goal))
	return evidence, plausible
}

func clipLearningText(text string, limit int) string {
	text = strings.TrimSpace(text)
	if utf8.RuneCountInString(text) <= limit {
		return text
	}
	return string([]rune(text)[:limit])
}

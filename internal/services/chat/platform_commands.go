package chat

import "context"

// SteerSession targets the turn active when a platform command is handled.
func (s *ChatService) SteerSession(ctx context.Context, sessionID, submissionID, content string) (SteeringMessage, error) {
	value, ok := s.turnInboxes.Load(sessionID)
	if !ok {
		return SteeringMessage{}, ErrStaleTurn
	}
	return s.Steer(ctx, sessionID, value.(*turnInbox).id, submissionID, content)
}

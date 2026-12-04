package domain

import "time"

type ScheduleKind string

const (
	ScheduleKindOnce     ScheduleKind = "once"
	ScheduleKindInterval ScheduleKind = "interval"
	ScheduleKindCron     ScheduleKind = "cron"
)

type ScheduleSpec struct {
	Kind            ScheduleKind `json:"kind"`
	RunAt           time.Time    `json:"runAt,omitempty"`
	IntervalMinutes int          `json:"intervalMinutes,omitempty"`
	CronExpr        string       `json:"cronExpr,omitempty"`
	Timezone        string       `json:"timezone,omitempty"`
}

type ScheduledTaskCreateInput struct {
	WorkingDirectory   string       `json:"workingDirectory"`
	Name               string       `json:"name"`
	Prompt             string       `json:"prompt"`
	SessionID          string       `json:"-"`
	Schedule           ScheduleSpec `json:"schedule"`
	Timezone           string       `json:"timezone"`
	ModelConfigID      string       `json:"modelConfigId"`
	ThinkingLevel      string       `json:"thinkingLevel"`
	ApprovalMode       string       `json:"approvalMode"`
	MaxRuns            int          `json:"maxRuns"`
	DeliveryTarget     string       `json:"deliveryTarget"`
	DeliveryThreadID   string       `json:"deliveryThreadId"`
	DeliveryOriginJSON string       `json:"-"`
}

type ScheduledTaskUpdateInput struct {
	Name               *string       `json:"name"`
	Prompt             *string       `json:"prompt"`
	SessionID          *string       `json:"-"`
	WorkingDirectory   *string       `json:"workingDirectory"`
	Schedule           *ScheduleSpec `json:"schedule"`
	Timezone           *string       `json:"timezone"`
	ModelConfigID      *string       `json:"modelConfigId"`
	ThinkingLevel      *string       `json:"thinkingLevel"`
	ApprovalMode       *string       `json:"approvalMode"`
	MaxRuns            *int          `json:"maxRuns"`
	DeliveryTarget     *string       `json:"deliveryTarget"`
	DeliveryThreadID   *string       `json:"deliveryThreadId"`
	DeliveryOriginJSON *string       `json:"-"`
}

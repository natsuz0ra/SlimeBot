package domain

import "context"

// LLMConfigStore persists LLM model configs.
type LLMConfigStore interface {
	ListLLMConfigs(ctx context.Context) ([]LLMConfig, error)
	GetLLMConfigByID(ctx context.Context, id string) (*LLMConfig, error)
	CreateLLMConfig(ctx context.Context, item LLMConfig) (*LLMConfig, error)
	UpdateLLMConfig(ctx context.Context, id string, item LLMConfig) error
	DeleteLLMConfig(ctx context.Context, id string) error
}

type LLMProviderStore interface {
	ListLLMProviders(ctx context.Context) ([]LLMProvider, error)
	GetLLMProvider(ctx context.Context, id string) (*LLMProvider, error)
	CreateLLMProvider(ctx context.Context, item LLMProvider) (*LLMProvider, error)
	UpdateLLMProvider(ctx context.Context, id string, update func(LLMProvider) (LLMProvider, error)) error
	DeleteLLMProvider(ctx context.Context, id string) error
}

// MCPConfigStore persists MCP server configs.
type MCPConfigStore interface {
	ListMCPConfigs(ctx context.Context) ([]MCPConfig, error)
	CreateMCPConfig(ctx context.Context, item MCPConfig) (*MCPConfig, error)
	UpdateMCPConfig(ctx context.Context, id string, item MCPConfig) error
	DeleteMCPConfig(ctx context.Context, id string) error
}

// MessagePlatformConfigStore persists message platform configs.
type MessagePlatformConfigStore interface {
	ListMessagePlatformConfigs(ctx context.Context) ([]MessagePlatformConfig, error)
	GetMessagePlatformConfigByID(ctx context.Context, id string) (*MessagePlatformConfig, error)
	CreateMessagePlatformConfig(ctx context.Context, item MessagePlatformConfig) (*MessagePlatformConfig, error)
	UpdateMessagePlatformConfig(ctx context.Context, id string, item MessagePlatformConfig) error
	SetMessagePlatformHomeChannel(ctx context.Context, id, platform, chatID string) error
	DeleteMessagePlatformConfig(ctx context.Context, id string) error
}

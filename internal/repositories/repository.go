package repositories

import (
	"context"
	"sync"

	"slimebot/internal/domain"

	"gorm.io/gorm"
)

// Interface compliance checks at compile time.
var (
	_ domain.ChatStore                  = (*Repository)(nil)
	_ domain.ChatTurnCompleter          = (*Repository)(nil)
	_ domain.SessionStore               = (*Repository)(nil)
	_ domain.LLMConfigStore             = (*Repository)(nil)
	_ domain.LLMProviderStore           = (*Repository)(nil)
	_ domain.MCPConfigStore             = (*Repository)(nil)
	_ domain.MessagePlatformConfigStore = (*Repository)(nil)
	_ domain.PlatformSessionStore       = (*Repository)(nil)
	_ domain.SettingsStore              = (*Repository)(nil)
	_ domain.AgentStore                 = (*Repository)(nil)
	_ domain.TeamStore                  = (*Repository)(nil)
)

type Repository struct {
	db          *gorm.DB
	configStore ConfigStore
	acpMu       sync.Mutex
}

// ConfigStore persists declarative configuration independently of runtime state.
type ConfigStore interface {
	domain.LLMProviderStore
	domain.LLMConfigStore
	domain.MCPConfigStore
	domain.MessagePlatformConfigStore
	domain.SettingsReaderWriter
	ListEnabledMCPConfigs(context.Context) ([]domain.MCPConfig, error)
	GetMessagePlatformConfigByPlatform(context.Context, string) (*domain.MessagePlatformConfig, error)
	ListACPConfigs(context.Context) ([]domain.ACPConfig, error)
	GetACPConfig(context.Context, string) (domain.ACPConfig, error)
	CreateACPConfig(context.Context, *domain.ACPConfig) error
	UpdateACPConfig(context.Context, *domain.ACPConfig) error
	DeleteACPConfig(context.Context, string) error
}

// New constructs a Repository.
func New(db *gorm.DB) *Repository {
	return &Repository{db: db}
}

func NewWithConfigStore(db *gorm.DB, store ConfigStore) *Repository {
	return &Repository{db: db, configStore: store}
}

func (r *Repository) dbWithContext(ctx context.Context) *gorm.DB {
	if ctx == nil {
		return r.db
	}
	return r.db.WithContext(ctx)
}

// Close releases the underlying database connection.
func (r *Repository) Close() error {
	sqlDB, err := r.db.DB()
	if err != nil {
		return err
	}
	return sqlDB.Close()
}

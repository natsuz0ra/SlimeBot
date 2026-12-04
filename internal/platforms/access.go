package platforms

import (
	"encoding/json"
	"strings"
)

type AccessPolicy struct {
	AllowedUsers      map[string]struct{}
	CommandAdmins     map[string]struct{}
	AllowedCommands   map[string]struct{}
	AllowAllUsers     *bool
	RequireMention    *bool
	FreeResponseChats map[string]struct{}
	HomeChannel       string
	ShowToolProgress  bool
}

func ParseAccessPolicy(raw string) (AccessPolicy, error) {
	var cfg struct {
		AllowedUsers      string `json:"allowedUsers"`
		CommandAdmins     string `json:"commandAdmins"`
		AllowedCommands   string `json:"allowedCommands"`
		AllowAllUsers     *bool  `json:"allowAllUsers"`
		RequireMention    *bool  `json:"requireMention"`
		FreeResponseChats string `json:"freeResponseChats"`
		HomeChannel       string `json:"homeChannel"`
		ShowToolProgress  bool   `json:"showToolProgress"`
	}
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		return AccessPolicy{}, err
	}
	return AccessPolicy{
		AllowedUsers: parseAccessIDs(cfg.AllowedUsers), AllowAllUsers: cfg.AllowAllUsers,
		CommandAdmins: parseAccessIDs(cfg.CommandAdmins), AllowedCommands: parseAccessIDs(strings.ToLower(cfg.AllowedCommands)),
		RequireMention: cfg.RequireMention, FreeResponseChats: parseAccessIDs(cfg.FreeResponseChats),
		HomeChannel: strings.TrimSpace(cfg.HomeChannel), ShowToolProgress: cfg.ShowToolProgress,
	}, nil
}

func (p AccessPolicy) SetCommandAccess(message *InboundMessage) {
	_, admin := p.CommandAdmins[message.SenderID]
	message.commandAdmin = admin
	message.canRunCommand = func(name string) bool {
		if admin || !message.IsGroup {
			return true
		}
		_, allowed := p.AllowedCommands[name]
		_, slashAllowed := p.AllowedCommands["/"+name]
		return allowed || slashAllowed
	}
}

func parseAccessIDs(raw string) map[string]struct{} {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	ids := make(map[string]struct{})
	for _, value := range strings.FieldsFunc(raw, func(r rune) bool { return r == ',' || r == '\n' || r == '\r' }) {
		if id := strings.TrimSpace(value); id != "" {
			ids[id] = struct{}{}
		}
	}
	return ids
}

func (p AccessPolicy) AllowsSender(senderID string) bool {
	if p.AllowedUsers != nil {
		_, allowed := p.AllowedUsers[strings.TrimSpace(senderID)]
		return allowed
	}
	return p.AllowAllUsers == nil || *p.AllowAllUsers
}

func (p AccessPolicy) Allows(message InboundMessage) bool {
	if !p.AllowsSender(message.SenderID) {
		return false
	}
	if !message.IsGroup || message.IsMentioned || p.RequireMention != nil && !*p.RequireMention {
		return true
	}
	_, free := p.FreeResponseChats[strings.TrimSpace(message.ChatID)]
	return free
}

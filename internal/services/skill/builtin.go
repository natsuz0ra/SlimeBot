package skill

import (
	_ "embed"

	"slimebot/internal/domain"
)

const slimeBotSkillID = "slimebot:builtin:slimebot"

//go:embed builtin/slimebot/SKILL.md
var slimeBotSkillMarkdown []byte

func slimeBotHelpSkill(state map[string]bool) (domain.Skill, error) {
	name, description, err := parseSkillFrontmatter(string(slimeBotSkillMarkdown))
	if err != nil {
		return domain.Skill{}, err
	}
	enabled, found := state[slimeBotSkillID]
	return domain.Skill{
		ID: slimeBotSkillID, Name: name, Description: description,
		Source: "builtin", SourceLabel: "SlimeBot", Provider: "slimebot", ReadOnly: true, Enabled: !found || enabled,
	}, nil
}

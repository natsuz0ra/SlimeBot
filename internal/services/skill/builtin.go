package skill

import (
	"embed"
	"io/fs"

	"slimebot/internal/domain"
)

const slimeBotSkillID = "slimebot:builtin:slimebot"
const slimeBotSkillDir = "builtin/slimebot/"

//go:embed builtin/slimebot/SKILL.md builtin/slimebot/references/*.md
var slimeBotSkillFS embed.FS

func slimeBotHelpSkill() (domain.Skill, error) {
	raw, err := slimeBotSkillFS.ReadFile(slimeBotSkillDir + "SKILL.md")
	if err != nil {
		return domain.Skill{}, err
	}
	name, description, err := parseSkillFrontmatter(string(raw))
	if err != nil {
		return domain.Skill{}, err
	}
	return domain.Skill{
		ID: slimeBotSkillID, Name: name, Description: description,
		Source: "builtin", SourceLabel: "SlimeBot", Provider: "slimebot", ReadOnly: true, Enabled: true, Hidden: true,
	}, nil
}

func slimeBotSkillResources() ([]string, error) {
	files, err := fs.Glob(slimeBotSkillFS, slimeBotSkillDir+"references/*.md")
	for i, file := range files {
		files[i] = file[len(slimeBotSkillDir):]
	}
	return files, err
}

package clicmd

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"slimebot/internal/configstore"
	"slimebot/internal/constants"
	"slimebot/internal/mcp"
	"slimebot/internal/runtime"
	"slimebot/internal/sandbox"
	"slimebot/internal/servicecontrol"
	"slimebot/internal/services/agents"
	"slimebot/internal/services/computer"
	"slimebot/internal/services/privacy"
	"slimebot/internal/services/skill"
)

func (c *invocation) instructions() error {
	svc := agents.NewService(runtime.GlobalAgentsPath())
	if c.action == "set" {
		var text string
		if len(c.args) > 0 {
			text = c.args[0]
		} else {
			var err error
			text, err = c.input()
			if err != nil {
				return err
			}
			if text == "" {
				return invalid("provide instructions as text or on stdin")
			}
		}
		return c.done(svc.UpdateGlobal(c.ctx, text))
	}
	file, err := svc.ReadGlobal(c.ctx)
	if err != nil {
		return err
	}
	if c.action == "edit" {
		return c.done(c.edit(file.Path))
	}
	return c.output(file.Content)
}

func (c *invocation) skills() error {
	cwd, err := os.Getwd()
	if err != nil {
		return err
	}
	root := c.cfg.SkillsRoot
	sources := append(skill.DefaultGlobalSkillSources(), skill.ProjectSkillSources(cwd)...)
	svc := skill.NewSkillRuntimeServiceWithOptions(skill.NewFileSystemSkillStore(root), root, skill.SkillRuntimeOptions{Sources: sources, IncludeBuiltin: true})
	items, err := svc.ListSkills()
	if err != nil {
		return err
	}
	if c.action == "list" {
		return c.output(items)
	}
	for _, item := range items {
		if item.ID == c.args[0] {
			if c.action == "remove" {
				if item.ReadOnly {
					return invalid("external skills cannot be removed")
				}
				return c.done(svc.DeleteSkillByID(item.ID))
			}
			return c.done(svc.SetSkillEnabled(item.ID, c.action == "enable"))
		}
	}
	return invalid("unknown skill %q", c.args[0])
}

func (c *invocation) privacy() error {
	svc := privacy.NewService(c.store, filepath.Join(filepath.Dir(c.cfg.DBPath), "privacy"))
	defer svc.Close()
	if c.action == "preview" {
		result, err := svc.Preview(c.ctx, c.args[0])
		if err != nil {
			return err
		}
		return c.output(result)
	}
	cfg, err := svc.GetConfig(c.ctx)
	if err != nil {
		return err
	}
	if c.action == "status" {
		return c.output(cfg)
	}
	if c.action == "mode" {
		cfg.ModelMode = c.args[0]
		if cfg.ModelMode != privacy.ModeRules && cfg.ModelMode != privacy.ModeStrict && cfg.ModelMode != privacy.ModeSmart {
			return invalid("expected smart, rules or strict")
		}
	} else {
		cfg.Enabled = c.action == "on"
	}
	return c.done(svc.UpdateWithMappingSettings(c.ctx, cfg, nil, nil))
}

func (c *invocation) doctor() error {
	checks := map[string]string{}
	checks["service"] = "unavailable"
	if service, err := servicecontrol.Status(); err == nil {
		checks["service"] = service
	}
	checks["daemon"] = "unavailable"
	if state, err := runtime.ReadDaemonState(); err == nil && runtime.IsPIDAlive(state.PID) {
		if _, err = runtime.ProbeDaemon(c.ctx, state); err == nil {
			checks["daemon"] = "running"
		}
	}
	driver := computer.NewService()
	defer driver.Close()
	checks["cua"] = "not installed"
	if status := driver.LocalStatus(); status.Installed {
		checks["cua"] = status.Executable
	}
	checks["storage"] = "writable"
	dir := filepath.Dir(c.cfg.DBPath)
	for {
		if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) || filepath.Dir(dir) == dir {
			break
		}
		dir = filepath.Dir(dir)
	}
	f, err := os.CreateTemp(dir, ".slimebot-doctor-*")
	if err != nil {
		checks["storage"] = err.Error()
	} else {
		f.Close()
		os.Remove(f.Name())
	}
	checks["config"] = "valid"
	checks["defaultModel"] = "not configured"
	checks["provider"] = "not configured"
	checks["mcp"] = "not checked"
	checks["sandbox"] = "not checked"
	modelInvalid := false
	store, err := openStore(c.cfg)
	if err != nil {
		checks["config"] = err.Error()
	} else {
		data, err := os.ReadFile(c.cfg.ConfigPath)
		if err == nil {
			err = configstore.Validate(data)
		}
		if err != nil {
			checks["config"] = err.Error()
		}
		id, _ := store.GetSetting(c.ctx, constants.SettingDefaultModel)
		if id != "" {
			if acpID, isACP := strings.CutPrefix(id, "acp:"); isACP {
				acpCfg, err := store.GetACPConfig(c.ctx, acpID)
				if err != nil {
					modelInvalid = true
					checks["defaultModel"] = err.Error()
				} else {
					checks["defaultModel"] = id
					if strings.TrimSpace(acpCfg.Command) != "" {
						checks["provider"] = "acp configured"
					} else {
						modelInvalid = true
						checks["provider"] = "missing ACP command"
					}
				}
			} else {
				model, err := store.GetLLMConfigByID(c.ctx, id)
				if err != nil {
					modelInvalid = true
					checks["defaultModel"] = err.Error()
				} else {
					checks["defaultModel"] = id
					if validEndpoint(model.BaseURL) && model.APIKey != "" {
						checks["provider"] = model.Provider + " configured"
					} else {
						modelInvalid = true
						checks["provider"] = "invalid endpoint or missing credentials"
					}
				}
			}
		}
		servers, err := store.ListMCPConfigs(c.ctx)
		checks["mcp"] = "valid"
		if err != nil {
			checks["mcp"] = err.Error()
		}
		for _, item := range servers {
			cfg, err := mcp.ParseAndValidateConfig(item.Config)
			if err != nil || cfg.Transport != "stdio" && !validEndpoint(cfg.URL) {
				checks["mcp"] = "invalid server: " + item.Name
				break
			}
		}
		mode, _ := store.GetSetting(c.ctx, constants.SettingCLISandboxMode)
		policy, err := sandbox.NewPolicy(sandbox.Config{Mode: sandbox.Mode(mode)})
		if err == nil {
			checks["sandbox"] = string(policy.Mode())
			err = sandbox.CheckRunner(policy)
		}
		if err != nil {
			checks["sandbox"] = err.Error()
		}
	}
	if err := c.output(checks); err != nil {
		return err
	}
	if modelInvalid || checks["config"] != "valid" || checks["mcp"] != "valid" {
		return invalid("configuration checks failed")
	}
	if checks["storage"] != "writable" {
		return errors.New("storage check failed")
	}
	return nil
}

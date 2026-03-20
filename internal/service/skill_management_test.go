package service

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"autocontentuploadai/internal/agent"
)

func TestInstallSystemSkillCopiesFolderAndReloadsAgent(t *testing.T) {
	projectDir := t.TempDir()
	systemDir := t.TempDir()

	sourceSkillDir := filepath.Join(systemDir, "skill-installer")
	if err := os.MkdirAll(sourceSkillDir, 0o755); err != nil {
		t.Fatalf("mkdir system skill: %v", err)
	}
	skillBody := `---
name: skill-installer
description: Install skills into the project.
---

Use this skill to install project skills.`
	if err := os.WriteFile(filepath.Join(sourceSkillDir, "SKILL.md"), []byte(skillBody), 0o644); err != nil {
		t.Fatalf("write system skill: %v", err)
	}

	client := agent.NewClient("http://example.com", "key", "model", time.Second, projectDir)
	svc := NewAdminService(nil, client, nil, nil, nil, nil, "default", "UTC", time.Minute)
	svc.ConfigureSkillDirs(projectDir, systemDir)

	installed, err := svc.InstallSystemSkill(context.Background(), "skill-installer")
	if err != nil {
		t.Fatalf("install system skill: %v", err)
	}
	if _, err := os.Stat(filepath.Join(projectDir, "skill-installer", "SKILL.md")); err != nil {
		t.Fatalf("installed skill missing: %v", err)
	}
	if filepath.Base(installed.TargetPath) != "skill-installer" {
		t.Fatalf("unexpected target path: %s", installed.TargetPath)
	}

	skills := svc.AgentSkills()
	found := false
	for _, skill := range skills {
		if skill.Name == "skill-installer" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("installed skill was not reloaded into agent")
	}
}

func TestCreateProjectSkillCreatesFolderAndReloadsAgent(t *testing.T) {
	projectDir := t.TempDir()

	client := agent.NewClient("http://example.com", "key", "model", time.Second, projectDir)
	svc := NewAdminService(nil, client, nil, nil, nil, nil, "default", "UTC", time.Minute)
	svc.ConfigureSkillDirs(projectDir, "")

	created, err := svc.CreateProjectSkill(context.Background(), "Lead Hunter", "Find lead sources.", "Use this skill to find and organize lead sources.")
	if err != nil {
		t.Fatalf("create project skill: %v", err)
	}
	if filepath.Base(created.TargetPath) != "lead-hunter" {
		t.Fatalf("unexpected skill slug path: %s", created.TargetPath)
	}
	if _, err := os.Stat(filepath.Join(projectDir, "lead-hunter", "SKILL.md")); err != nil {
		t.Fatalf("created skill missing: %v", err)
	}

	skills := svc.AgentSkills()
	found := false
	for _, skill := range skills {
		if skill.Name == "Lead Hunter" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("created skill was not reloaded into agent")
	}
}

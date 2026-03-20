package agent

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadSkillsFromDirSupportsFilesAndFolders(t *testing.T) {
	root := t.TempDir()

	fileSkill := `---
name: flat-skill
description: Flat file skill.
---

Use this flat skill.`
	if err := os.WriteFile(filepath.Join(root, "flat-skill.md"), []byte(fileSkill), 0o644); err != nil {
		t.Fatalf("write flat skill: %v", err)
	}

	folderDir := filepath.Join(root, "folder-skill")
	if err := os.MkdirAll(folderDir, 0o755); err != nil {
		t.Fatalf("mkdir folder skill: %v", err)
	}
	folderSkill := `---
name: folder-skill
description: Folder skill.
---

Use this folder skill.`
	if err := os.WriteFile(filepath.Join(folderDir, "SKILL.md"), []byte(folderSkill), 0o644); err != nil {
		t.Fatalf("write folder skill: %v", err)
	}

	skills := loadSkillsFromDir(root, "system")
	if len(skills) != 2 {
		t.Fatalf("expected 2 skills, got %d", len(skills))
	}
	if skills[0].Name != "flat-skill" {
		t.Fatalf("expected first skill flat-skill, got %q", skills[0].Name)
	}
	if skills[1].Name != "folder-skill" {
		t.Fatalf("expected second skill folder-skill, got %q", skills[1].Name)
	}
}

func TestSelectRelevantSkillsUsesTriggersAndAlwaysOn(t *testing.T) {
	skills := []skill{
		{Name: "always", AlwaysOn: true},
		{Name: "notebooklm_library_operator", Triggers: []string{"notebooklm", "add notebook"}},
		{Name: "facebook_style_packs", Triggers: []string{"facebook", "fanpage"}},
	}

	selected := filterRelevantSkills(skills, "dang nhap notebooklm va add notebook cho toi")
	if len(selected) < 2 {
		t.Fatalf("expected always-on + notebook skill, got %#v", selected)
	}
	if selected[0].Name != "always" {
		t.Fatalf("expected always-on skill first, got %#v", selected)
	}
	foundNotebook := false
	for _, item := range selected {
		if item.Name == "notebooklm_library_operator" {
			foundNotebook = true
		}
		if item.Name == "facebook_style_packs" {
			t.Fatalf("did not expect unrelated facebook skill in %#v", selected)
		}
	}
	if !foundNotebook {
		t.Fatalf("expected notebook skill in %#v", selected)
	}
}

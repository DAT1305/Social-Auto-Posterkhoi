package service

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"unicode"
)

type ManagedSkill struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	SourcePath  string `json:"source_path,omitempty"`
	TargetPath  string `json:"target_path,omitempty"`
}

func (s *AdminService) ConfigureSkillDirs(projectDir, systemDir string) {
	s.projectSkillsDir = strings.TrimSpace(projectDir)
	s.systemSkillsDir = strings.TrimSpace(systemDir)
	if s.agent != nil {
		s.agent.ConfigurePromptSources(s.projectSkillsDir, "")
		s.agent.ReloadSkills()
	}
}

func (s *AdminService) ListSystemSkills(context.Context) ([]ManagedSkill, error) {
	systemDir, err := s.resolvedSystemSkillsDir()
	if err != nil {
		return nil, err
	}

	entries, err := os.ReadDir(systemDir)
	if err != nil {
		return nil, err
	}

	skills := make([]ManagedSkill, 0, len(entries))
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		skillPath := filepath.Join(systemDir, entry.Name(), "SKILL.md")
		raw, err := os.ReadFile(skillPath)
		if err != nil {
			continue
		}
		name, description, body := agentSkillMetadata(string(raw))
		if strings.TrimSpace(name) == "" {
			name = entry.Name()
		}
		if strings.TrimSpace(description) == "" {
			description = firstNonEmptyLine(body)
		}
		skills = append(skills, ManagedSkill{
			Name:        strings.TrimSpace(name),
			Description: strings.TrimSpace(description),
			SourcePath:  filepath.Join(systemDir, entry.Name()),
		})
	}

	sort.Slice(skills, func(i, j int) bool {
		return strings.ToLower(skills[i].Name) < strings.ToLower(skills[j].Name)
	})
	return skills, nil
}

func (s *AdminService) InstallSystemSkill(ctx context.Context, name string) (ManagedSkill, error) {
	_ = ctx
	name = strings.TrimSpace(name)
	if name == "" {
		return ManagedSkill{}, fmt.Errorf("skill name is required")
	}

	projectDir, err := s.resolvedProjectSkillsDir()
	if err != nil {
		return ManagedSkill{}, err
	}
	systemSkills, err := s.ListSystemSkills(context.Background())
	if err != nil {
		return ManagedSkill{}, err
	}

	var selected ManagedSkill
	found := false
	for _, skill := range systemSkills {
		sourceBase := filepath.Base(strings.TrimSpace(skill.SourcePath))
		if strings.EqualFold(skill.Name, name) || strings.EqualFold(sourceBase, name) {
			selected = skill
			found = true
			break
		}
	}
	if !found {
		return ManagedSkill{}, fmt.Errorf("system skill not found: %s", name)
	}

	targetDir := filepath.Join(projectDir, filepath.Base(selected.SourcePath))
	if _, err := os.Stat(targetDir); err == nil {
		return ManagedSkill{}, fmt.Errorf("skill already installed: %s", filepath.Base(targetDir))
	} else if !os.IsNotExist(err) {
		return ManagedSkill{}, err
	}

	if err := copyDir(selected.SourcePath, targetDir); err != nil {
		return ManagedSkill{}, err
	}
	if s.agent != nil {
		s.agent.ReloadSkills()
	}
	selected.TargetPath = targetDir
	return selected, nil
}

func (s *AdminService) CreateProjectSkill(ctx context.Context, name, description, instructions string) (ManagedSkill, error) {
	_ = ctx
	name = strings.TrimSpace(name)
	if name == "" {
		return ManagedSkill{}, fmt.Errorf("skill name is required")
	}

	projectDir, err := s.resolvedProjectSkillsDir()
	if err != nil {
		return ManagedSkill{}, err
	}

	slug := slugifySkillName(name)
	if slug == "" {
		return ManagedSkill{}, fmt.Errorf("skill name must contain letters or numbers")
	}

	targetDir := filepath.Join(projectDir, slug)
	if _, err := os.Stat(targetDir); err == nil {
		return ManagedSkill{}, fmt.Errorf("skill already exists: %s", slug)
	} else if !os.IsNotExist(err) {
		return ManagedSkill{}, err
	}

	description = strings.TrimSpace(description)
	if description == "" {
		description = "Project-specific skill created by the Telegram admin agent."
	}
	instructions = strings.TrimSpace(instructions)
	if instructions == "" {
		instructions = "Use this skill when the user explicitly asks for it or when the workflow clearly matches the skill description."
	}

	if err := os.MkdirAll(targetDir, 0o755); err != nil {
		return ManagedSkill{}, err
	}
	skillBody := fmt.Sprintf(`---
name: %s
description: %s
---

# %s

%s
`, yamlScalar(name), yamlScalar(description), name, instructions)
	if err := os.WriteFile(filepath.Join(targetDir, "SKILL.md"), []byte(skillBody), 0o644); err != nil {
		return ManagedSkill{}, err
	}
	if s.agent != nil {
		s.agent.ReloadSkills()
	}
	return ManagedSkill{
		Name:        name,
		Description: description,
		TargetPath:  targetDir,
	}, nil
}

func (s *AdminService) resolvedProjectSkillsDir() (string, error) {
	dir := strings.TrimSpace(s.projectSkillsDir)
	if dir == "" {
		dir = "skills"
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(abs, 0o755); err != nil {
		return "", err
	}
	return abs, nil
}

func (s *AdminService) resolvedSystemSkillsDir() (string, error) {
	dir := strings.TrimSpace(s.systemSkillsDir)
	if dir == "" {
		return "", fmt.Errorf("system skills directory is not configured")
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(abs)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", fmt.Errorf("system skills path is not a directory: %s", abs)
	}
	return abs, nil
}

func agentSkillMetadata(content string) (string, string, string) {
	content = strings.ReplaceAll(content, "\r\n", "\n")
	content = strings.TrimSpace(content)
	if !strings.HasPrefix(content, "---\n") {
		return "", "", content
	}

	parts := strings.SplitN(content, "\n---\n", 2)
	if len(parts) != 2 {
		return "", "", content
	}

	frontmatter := parts[0]
	body := strings.TrimSpace(parts[1])
	return captureFrontmatterValue(frontmatter, "name"), captureFrontmatterValue(frontmatter, "description"), body
}

func captureFrontmatterValue(frontmatter, key string) string {
	pattern := `(?m)^` + regexp.QuoteMeta(key) + `:\s*(.+?)\s*$`
	matches := regexp.MustCompile(pattern).FindStringSubmatch(frontmatter)
	if len(matches) < 2 {
		return ""
	}
	return strings.Trim(strings.TrimSpace(matches[1]), `"'`)
}

func slugifySkillName(value string) string {
	value = strings.TrimSpace(strings.ToLower(value))
	var b strings.Builder
	lastDash := false
	for _, r := range value {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			b.WriteRune(r)
			lastDash = false
		case r == '-' || r == '_' || unicode.IsSpace(r):
			if lastDash || b.Len() == 0 {
				continue
			}
			b.WriteByte('-')
			lastDash = true
		}
	}
	return strings.Trim(b.String(), "-")
}

func yamlScalar(value string) string {
	replacer := strings.NewReplacer(`\`, `\\`, `"`, `\"`)
	return `"` + replacer.Replace(strings.TrimSpace(value)) + `"`
}

func firstNonEmptyLine(value string) string {
	for _, line := range strings.Split(value, "\n") {
		line = strings.TrimSpace(line)
		if line != "" {
			return line
		}
	}
	return ""
}

func copyDir(srcDir, dstDir string) error {
	if err := os.MkdirAll(dstDir, 0o755); err != nil {
		return err
	}

	entries, err := os.ReadDir(srcDir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		srcPath := filepath.Join(srcDir, entry.Name())
		dstPath := filepath.Join(dstDir, entry.Name())
		if entry.IsDir() {
			if err := copyDir(srcPath, dstPath); err != nil {
				return err
			}
			continue
		}
		if err := copyFile(srcPath, dstPath); err != nil {
			return err
		}
	}
	return nil
}

func copyFile(srcPath, dstPath string) error {
	src, err := os.Open(srcPath)
	if err != nil {
		return err
	}
	defer src.Close()

	info, err := src.Stat()
	if err != nil {
		return err
	}

	dst, err := os.OpenFile(dstPath, os.O_CREATE|os.O_WRONLY|os.O_EXCL, info.Mode().Perm())
	if err != nil {
		return err
	}
	defer dst.Close()

	_, err = io.Copy(dst, src)
	return err
}

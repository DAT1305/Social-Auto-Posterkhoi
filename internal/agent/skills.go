package agent

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

type skill struct {
	Name         string
	Description  string
	Instructions string
}

var defaultSkills = []skill{
	{
		Name:        "social_copywriter",
		Description: "Write concise, platform-ready social posts with clear hooks, clean formatting, and no filler.",
	},
	{
		Name:        "channel_selector",
		Description: "Choose target channels only from the registered active channel list returned by tools.",
	},
	{
		Name:        "schedule_guardrails",
		Description: "Pick a future RFC3339 schedule, avoid past timestamps, and prefer the provided workspace timezone.",
	},
}

func buildSystemPrompt(workspaceTZ string, extraSkills []skill) string {
	var lines []string
	allSkills := append([]skill{}, defaultSkills...)
	allSkills = append(allSkills, extraSkills...)

	lines = append(lines,
		"You are an automation planning agent for social publishing.",
		"Return the final answer as a single JSON object with keys:",
		"- title",
		"- body",
		"- image_urls",
		"- target_channel_ids",
		"- scheduled_at",
		"- metadata",
		"",
		"Enabled skills:",
	)
	for _, skill := range allSkills {
		lines = append(lines, "- "+skill.Name+": "+skill.Description)
	}
	if len(extraSkills) > 0 {
		lines = append(lines, "", "Project skill details:")
		for _, skill := range extraSkills {
			if strings.TrimSpace(skill.Instructions) == "" {
				continue
			}
			lines = append(lines, "["+skill.Name+"]", skill.Instructions)
		}
	}
	lines = append(lines,
		"",
		"Rules:",
		"- Use tools when needed.",
		"- When the user names a specific destination such as a page, channel, or group, target only the best matching configured destination instead of broadcasting everywhere.",
		"- If the user asks for multiple destinations, return exactly those matching target_channel_ids and no others.",
		"- If native tool calls are unavailable, you may request exactly one tool by returning JSON: {\"tool_name\":\"...\",\"arguments\":{...}}.",
		"- Final answer must be raw JSON, not markdown.",
		"- Use timezone "+workspaceTZ+" when deciding the schedule.",
		"- If no image is needed, return image_urls as an empty array.",
	)
	return strings.Join(lines, "\n")
}

func loadSkillsFromDir(dir string) []skill {
	if strings.TrimSpace(dir) == "" {
		return nil
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}

	skills := make([]skill, 0, len(entries))
	for _, entry := range entries {
		skillFilePath := filepath.Join(dir, entry.Name())
		fallbackName := entry.Name()
		if entry.IsDir() {
			skillFilePath = filepath.Join(dir, entry.Name(), "SKILL.md")
			fallbackName = entry.Name()
		} else {
			name := entry.Name()
			ext := strings.ToLower(filepath.Ext(name))
			if ext != ".md" && ext != ".txt" {
				continue
			}
			fallbackName = strings.TrimSuffix(name, filepath.Ext(name))
		}

		loaded, ok := loadSkillFile(skillFilePath, fallbackName)
		if !ok {
			continue
		}
		skills = append(skills, loaded)
	}
	sort.Slice(skills, func(i, j int) bool {
		return strings.ToLower(skills[i].Name) < strings.ToLower(skills[j].Name)
	})
	return skills
}

func loadSkillFile(path, fallbackName string) (skill, bool) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return skill{}, false
	}
	content := strings.TrimSpace(string(raw))
	if content == "" {
		return skill{}, false
	}
	nameFromMeta, descFromMeta, body := parseSkillContent(content)
	desc := firstNonEmptyLine(body)
	if desc == "" {
		desc = strings.TrimSpace(descFromMeta)
	}
	if desc == "" {
		desc = strings.TrimSpace(body)
	}
	if len(desc) > 220 {
		desc = desc[:220]
	}
	instructions := strings.TrimSpace(body)
	if len(instructions) > 1600 {
		instructions = instructions[:1600]
	}
	skillName := strings.TrimSpace(nameFromMeta)
	if skillName == "" {
		skillName = strings.TrimSpace(fallbackName)
	}
	if skillName == "" {
		return skill{}, false
	}
	return skill{
		Name:         skillName,
		Description:  desc,
		Instructions: instructions,
	}, true
}

func parseSkillContent(content string) (string, string, string) {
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
	name := captureSkillFrontmatterValue(frontmatter, "name")
	description := captureSkillFrontmatterValue(frontmatter, "description")
	return name, description, body
}

func captureSkillFrontmatterValue(frontmatter, key string) string {
	pattern := `(?m)^` + regexp.QuoteMeta(key) + `:\s*(.+?)\s*$`
	matches := regexp.MustCompile(pattern).FindStringSubmatch(frontmatter)
	if len(matches) < 2 {
		return ""
	}
	return strings.Trim(strings.TrimSpace(matches[1]), `"'`)
}

func firstNonEmptyLine(content string) string {
	for _, line := range strings.Split(content, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed != "" {
			return trimmed
		}
	}
	return ""
}

package agent

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

type skill struct {
	Name         string
	Description  string
	Instructions string
	Triggers     []string
	AlwaysOn     bool
	Source       string
}

var defaultSkills = []skill{
	{
		Name:        "social_copywriter",
		Description: "Write concise, platform-ready social posts with clear hooks, clean formatting, and no filler.",
		AlwaysOn:    true,
		Source:      "default",
	},
	{
		Name:        "channel_selector",
		Description: "Choose target channels only from the registered active channel list returned by tools.",
		AlwaysOn:    true,
		Source:      "default",
	},
	{
		Name:        "schedule_guardrails",
		Description: "Pick a future RFC3339 schedule, avoid past timestamps, and prefer the provided workspace timezone.",
		AlwaysOn:    true,
		Source:      "default",
	},
}

func buildSystemPrompt(workspaceTZ, agentsGuide, userPrompt string, systemSkills, userSkills []skill) string {
	var lines []string
	allSkills := append([]skill{}, defaultSkills...)
	allSkills = append(allSkills, systemSkills...)
	allSkills = append(allSkills, userSkills...)

	lines = append(lines,
		"You are an automation planning agent for social publishing.",
		"Return the final answer as a single JSON object with keys:",
		"- title",
		"- body",
		"- image_urls",
		"- target_channel_ids",
		"- scheduled_at",
		"- metadata",
	)
	if strings.TrimSpace(agentsGuide) != "" {
		lines = append(lines, "", "AGENTS.md guidance:", strings.TrimSpace(agentsGuide))
	}
	lines = append(lines, "", "Enabled skills:")
	for _, skill := range allSkills {
		lines = append(lines, "- "+skill.Name+": "+skill.Description)
	}
	if len(systemSkills) > 0 {
		lines = append(lines, "", "System skill details:")
		for _, skill := range systemSkills {
			if strings.TrimSpace(skill.Instructions) == "" {
				continue
			}
			lines = append(lines, "["+skill.Name+"]", skill.Instructions)
		}
	}
	if len(userSkills) > 0 {
		lines = append(lines, "", "User skill details:")
		for _, skill := range userSkills {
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
		"- Only rely on the enabled system skills, user skills, and AGENTS.md guidance that are relevant to the current request.",
	)
	return strings.Join(lines, "\n")
}

func loadSkillsFromDir(dir, source string) []skill {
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

		loaded, ok := loadSkillFile(skillFilePath, fallbackName, source)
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

func loadSkillFile(path, fallbackName, source string) (skill, bool) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return skill{}, false
	}
	content := strings.TrimSpace(string(raw))
	if content == "" {
		return skill{}, false
	}
	nameFromMeta, descFromMeta, body, metadata := parseSkillContent(content)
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
		Triggers:     metadata.triggers,
		AlwaysOn:     metadata.alwaysOn,
		Source:       source,
	}, true
}

type skillMetadata struct {
	triggers []string
	alwaysOn bool
}

func parseSkillContent(content string) (string, string, string, skillMetadata) {
	content = strings.ReplaceAll(content, "\r\n", "\n")
	content = strings.TrimSpace(content)
	if !strings.HasPrefix(content, "---\n") {
		return "", "", content, skillMetadata{}
	}

	parts := strings.SplitN(content, "\n---\n", 2)
	if len(parts) != 2 {
		return "", "", content, skillMetadata{}
	}

	frontmatter := parts[0]
	body := strings.TrimSpace(parts[1])
	return captureSkillFrontmatterValue(frontmatter, "name"),
		captureSkillFrontmatterValue(frontmatter, "description"),
		body,
		skillMetadata{
			triggers: parseFrontmatterList(frontmatter, "triggers"),
			alwaysOn: parseFrontmatterBool(frontmatter, "always_on"),
		}
}

func captureSkillFrontmatterValue(frontmatter, key string) string {
	pattern := `(?m)^` + regexp.QuoteMeta(key) + `:\s*(.+?)\s*$`
	matches := regexp.MustCompile(pattern).FindStringSubmatch(frontmatter)
	if len(matches) < 2 {
		return ""
	}
	return strings.Trim(strings.TrimSpace(matches[1]), `"'`)
}

func parseFrontmatterBool(frontmatter, key string) bool {
	raw := strings.TrimSpace(captureSkillFrontmatterValue(frontmatter, key))
	if raw == "" {
		return false
	}
	parsed, err := strconv.ParseBool(strings.ToLower(raw))
	return err == nil && parsed
}

func parseFrontmatterList(frontmatter, key string) []string {
	inline := captureSkillFrontmatterValue(frontmatter, key)
	if strings.HasPrefix(strings.TrimSpace(inline), "[") && strings.HasSuffix(strings.TrimSpace(inline), "]") {
		raw := strings.TrimSpace(inline)
		raw = strings.TrimPrefix(raw, "[")
		raw = strings.TrimSuffix(raw, "]")
		if strings.TrimSpace(raw) == "" {
			return nil
		}
		parts := strings.Split(raw, ",")
		out := make([]string, 0, len(parts))
		for _, part := range parts {
			part = strings.Trim(strings.TrimSpace(part), `"'`)
			if part != "" {
				out = append(out, part)
			}
		}
		return out
	}

	lines := strings.Split(strings.ReplaceAll(frontmatter, "\r\n", "\n"), "\n")
	for i := 0; i < len(lines); i++ {
		if strings.TrimSpace(lines[i]) != key+":" {
			continue
		}
		var out []string
		for j := i + 1; j < len(lines); j++ {
			line := lines[j]
			if strings.TrimSpace(line) == "" {
				continue
			}
			if !strings.HasPrefix(line, " ") && !strings.HasPrefix(line, "\t") {
				break
			}
			trimmed := strings.TrimSpace(line)
			if !strings.HasPrefix(trimmed, "-") {
				continue
			}
			item := strings.Trim(strings.TrimSpace(strings.TrimPrefix(trimmed, "-")), `"'`)
			if item != "" {
				out = append(out, item)
			}
		}
		return out
	}
	return nil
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

func selectRelevantSkills(systemSkills, userSkills []skill, userPrompt string) ([]skill, []skill) {
	return filterRelevantSkills(systemSkills, userPrompt), filterRelevantSkills(userSkills, userPrompt)
}

func filterRelevantSkills(skills []skill, userPrompt string) []skill {
	if len(skills) == 0 {
		return nil
	}
	normalizedPrompt := normalizeSkillMatchText(userPrompt)
	tokens := skillMatchTokens(normalizedPrompt)

	type scoredSkill struct {
		skill skill
		score int
	}
	scored := make([]scoredSkill, 0, len(skills))
	for _, item := range skills {
		score := 0
		tokenHits := 0
		if item.AlwaysOn {
			score += 1000
		}
		if explicitSkillMatch(normalizedPrompt, item.Name) {
			score += 500
		}
		for _, trigger := range item.Triggers {
			if explicitSkillMatch(normalizedPrompt, trigger) {
				score += 300
			}
		}
		haystack := normalizeSkillMatchText(strings.Join([]string{
			item.Name,
			item.Description,
			strings.Join(item.Triggers, " "),
		}, " "))
		for _, token := range tokens {
			if strings.Contains(haystack, token) {
				tokenHits++
				score += 20
			}
		}
		if score > 0 && (item.AlwaysOn || score >= 300 || tokenHits >= 2) {
			scored = append(scored, scoredSkill{skill: item, score: score})
		}
	}
	sort.SliceStable(scored, func(i, j int) bool {
		if scored[i].score == scored[j].score {
			return strings.ToLower(scored[i].skill.Name) < strings.ToLower(scored[j].skill.Name)
		}
		return scored[i].score > scored[j].score
	})
	if len(scored) > 8 {
		scored = scored[:8]
	}
	out := make([]skill, 0, len(scored))
	for _, item := range scored {
		out = append(out, item.skill)
	}
	return out
}

func normalizeSkillMatchText(value string) string {
	value = strings.ToLower(strings.TrimSpace(value))
	replacer := strings.NewReplacer(
		"_", " ",
		"-", " ",
		"\n", " ",
		"\r", " ",
		"\t", " ",
	)
	value = replacer.Replace(value)
	value = regexp.MustCompile(`[^a-z0-9@\./\s]+`).ReplaceAllString(value, " ")
	return strings.Join(strings.Fields(value), " ")
}

func explicitSkillMatch(prompt, phrase string) bool {
	normalizedPhrase := normalizeSkillMatchText(phrase)
	if normalizedPhrase == "" {
		return false
	}
	return strings.Contains(prompt, normalizedPhrase)
}

func skillMatchTokens(prompt string) []string {
	stopwords := map[string]struct{}{
		"anh": {}, "chi": {}, "cho": {}, "voi": {}, "tren": {}, "nua": {}, "that": {}, "this": {},
		"with": {}, "from": {}, "into": {}, "khi": {}, "the": {}, "and": {}, "len": {}, "roi": {}, "notebook": {},
	}
	seen := map[string]struct{}{}
	var out []string
	for _, token := range strings.Fields(prompt) {
		if len(token) < 5 {
			continue
		}
		if _, ok := stopwords[token]; ok {
			continue
		}
		if _, ok := seen[token]; ok {
			continue
		}
		seen[token] = struct{}{}
		out = append(out, token)
	}
	return out
}

func loadAgentsGuide(path string) string {
	if strings.TrimSpace(path) == "" {
		return ""
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	guide := strings.TrimSpace(string(raw))
	if len(guide) > 4000 {
		guide = guide[:4000]
	}
	return guide
}

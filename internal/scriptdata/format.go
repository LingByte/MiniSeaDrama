// Copyright (c) 2026 lingbyte. All rights reserved.

package scriptdata

import (
	"regexp"
	"strings"
)

// 剧本排版：动作/描述段落前加 △，台词、场次头、集标题、结尾标记保持不变。
// 参考行业惯例（△ 表示无对白的动作说明）。
var (
	fmtSceneHeaderRE      = regexp.MustCompile(`(?i)^\s*\d+\s*[-–—]\s*\d+\s+.*\b(?:INT|EXT)\b`)
	fmtSceneHeaderLooseRE = regexp.MustCompile(`(?i)^\s*(?:INT|EXT)\.?\s`)
	fmtEpisodeRE          = regexp.MustCompile(`(?i)^\s*#{0,3}\s*\*{0,2}\s*(?:Episode|EP)\s*\d+`)
	fmtEndMarkerRE        = regexp.MustCompile(`(?i)^\s*[—–\-]*\s*(?:THE\s+)?END\s+OF\s+(?:EPISODE|SERIES|[A-Z]+)`)
	fmtInlineDialogRE     = regexp.MustCompile(`^[A-Z][A-Z0-9 .'’\-]{1,30}(?:\([^)]*\))?\s*:\s*\S`)
	fmtCueRE              = regexp.MustCompile(`^[A-Z][A-Z0-9 .'’\-]{0,30}(?:\([^)]*\))?$`)
	fmtSeparatorRE        = regexp.MustCompile(`^[-–—=_*·\s]{3,}$`)
)

const trianglePrefix = "△ "

// PrefixActionTriangles 给每个动作/描述段落加 △ 前缀。
// 台词行（角色名、括号提示、角色名后的台词）与场次头/集标题不加；已带 △ 的行跳过。
// 不依赖空行分段：逐行按「角色名 → 台词」状态机判断，混合排版也能重复调用。
func PrefixActionTriangles(text string) string {
	if strings.TrimSpace(text) == "" {
		return text
	}
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	lines := strings.Split(text, "\n")

	inDialogue := false
	for i, line := range lines {
		s := strings.TrimSpace(line)
		if s == "" {
			inDialogue = false
			continue
		}
		if isCharacterCue(stripEmphasis(s)) {
			inDialogue = true
			continue
		}
		if isStructuralLine(s) {
			inDialogue = false
			continue
		}
		if isInlineDialogue(stripEmphasis(s)) || isParenthetical(s) {
			continue
		}
		if inDialogue {
			// 角色名后的第一行台词
			inDialogue = false
			continue
		}
		lines[i] = trianglePrefix + strings.TrimLeft(line, " \t")
	}
	return strings.Join(lines, "\n")
}

// stripEmphasis 去掉 Markdown 加粗/斜体标记，如 **XIULAN** (CONT'D) → XIULAN (CONT'D)。
func stripEmphasis(s string) string {
	s = strings.ReplaceAll(s, "**", "")
	s = strings.ReplaceAll(s, "*", "")
	return strings.TrimSpace(s)
}

// isStructuralLine 集标题、场次头、结尾标记、已带 △、Markdown 标记等无需加 △。
func isStructuralLine(s string) bool {
	if strings.HasPrefix(s, "△") || strings.HasPrefix(s, ">") ||
		strings.HasPrefix(s, "#") || strings.HasPrefix(s, "*") ||
		strings.HasPrefix(s, "【") || fmtSeparatorRE.MatchString(s) {
		return true
	}
	return fmtEpisodeRE.MatchString(s) || fmtSceneHeaderRE.MatchString(s) ||
		fmtSceneHeaderLooseRE.MatchString(s) || fmtEndMarkerRE.MatchString(s)
}

// isCharacterCue 形如 EMILY、NURSE KATIE (O.S.) 的角色名行。
func isCharacterCue(s string) bool {
	return fmtCueRE.MatchString(s) && hasLetter(s)
}

// isInlineDialogue 形如 SU MOTHER: Look who finally decided to show up.
func isInlineDialogue(s string) bool {
	return fmtInlineDialogRE.MatchString(s)
}

// isParenthetical 形如 (under her breath) 的表演提示。
func isParenthetical(s string) bool {
	return strings.HasPrefix(s, "(") || strings.HasPrefix(s, "（")
}

func hasLetter(s string) bool {
	for _, r := range s {
		if (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z') {
			return true
		}
	}
	return false
}

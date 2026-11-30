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

	// —— 中文体例（麒麟AI短剧工作流）——
	// 集标题：# 第1集《标题》 / 第1集
	fmtEpisodeZHRE = regexp.MustCompile(`^\s*#{0,3}\s*第\s*\d+\s*集`)
	// 中文场次头：1-1 沈家客厅（内） 日 / [1]-[1] [日] [内] [地点]
	fmtSceneHeaderZHRE = regexp.MustCompile(`^\s*\[?\d+\]?\s*[-–—]\s*\[?\d+\]?\s+\S`)
	// 结尾：全剧完。/ 第N集完 / 本集完
	fmtEndZHRE = regexp.MustCompile(`^\s*(?:全剧完|第\s*\d+\s*集\s*完|本集完)[。.]?\s*$`)
	// 中文内联台词：苏晓兰（攥着碗边，小声）：**奶奶，还有饭吗？** / 赵桂兰：锅里温着呢。
	// 也覆盖「XX旁白：**画外心声**」与拉丁名角色（Lily：… / Henry：（摘下眼镜）…）。
	fmtInlineDialogZHRE = regexp.MustCompile(`^(?:[\p{Han}][\p{Han}A-Za-z0-9·]{0,20}|[A-Za-z][A-Za-z0-9 .'’\-]{0,20})(?:旁白|OS|os)?(?:[（(][^）)]{0,60}[）)])?\s*[:：]\s*\S`)
	// 独立中文角色名行：苏晓兰 / 苏晓兰（冷笑）
	fmtCueZHRE = regexp.MustCompile(`^(?:[\p{Han}][\p{Han}A-Za-z0-9·]{0,20}|[A-Za-z][A-Za-z0-9 .'’\-]{0,20})(?:[（(][^）)]{0,60}[）)])?$`)
	// 「角色名（神态，语气）：」独占一行，下一行才是台词
	fmtDialogueLeadZHRE = regexp.MustCompile(`^(?:[\p{Han}][\p{Han}A-Za-z0-9·]{0,20}|[A-Za-z][A-Za-z0-9 .'’\-]{0,20})(?:[（(][^）)]{0,60}[）)])?\s*[:：]\s*$`)
	// 内景/外景 场次头：内景 · 伦敦 · 金融城写字楼 · 夜
	fmtSceneHeaderCNRE = regexp.MustCompile(`^\s*(?:内景|外景)\s*[·・\-—:：]`)
	// 道具行 / 出场人物行 / 场景要素行
	fmtStageMetaZHRE = regexp.MustCompile(`^(?:道具|出场人物|场景|地点|时间|人物)\s*[:：]`)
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
		if fmtDialogueLeadZHRE.MatchString(stripEmphasis(s)) {
			inDialogue = true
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
		fmtSceneHeaderLooseRE.MatchString(s) || fmtEndMarkerRE.MatchString(s) ||
		// 中文体例
		fmtEpisodeZHRE.MatchString(s) || fmtSceneHeaderZHRE.MatchString(s) ||
		fmtSceneHeaderCNRE.MatchString(s) ||
		fmtEndZHRE.MatchString(s) || fmtStageMetaZHRE.MatchString(s)
}

// isCharacterCue 形如 EMILY、NURSE KATIE (O.S.) 的角色名行；中文形如「苏晓兰」「苏晓兰（冷笑）」。
func isCharacterCue(s string) bool {
	if fmtCueZHRE.MatchString(s) {
		return true
	}
	return fmtCueRE.MatchString(s) && hasLetter(s)
}

// isInlineDialogue 形如 SU MOTHER: Look who finally decided to show up.
// 中文形如「苏晓兰（小声）：**奶奶，还有饭吗？**」「赵桂兰旁白：**孩子饿不饿……**」。
func isInlineDialogue(s string) bool {
	return fmtInlineDialogRE.MatchString(s) || fmtInlineDialogZHRE.MatchString(s)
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

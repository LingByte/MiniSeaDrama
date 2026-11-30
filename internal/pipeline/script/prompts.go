// Copyright (c) 2026 lingbyte. All rights reserved.

package script

import (
	"encoding/json"
	"fmt"
	"strings"
)

const planSchema = `{
  "title_cn": "中文剧名",
  "title_en": "English Title",
  "logline": "一句话卖点，≤40字",
  "plot_summary": ["段1", "段2", "段3"],
  "categories": {"main": "主类别", "subs": ["标签"], "shelf": "货架定位"},
  "cover": {"visual": "", "palette": "", "composition": "", "title": "", "tagline": ""},
  "episodes": [
    {"number": 1, "event": "本集事件一句话", "emotion": "情绪词", "scenes": ["场1", "场2"], "hook": "结尾钩子"}
  ]
}`

// 国内漫剧专用 schema：全中文，没有 title_en，人物名要求中文。
const planSchemaZH = `{
  "title_cn": "中文剧名（必填，≤12字）",
  "logline": "一句话卖点（中文，≤40字）",
  "plot_summary": ["中文段1", "中文段2", "中文段3"],
  "categories": {"main": "主类别中文", "subs": ["中文标签"], "shelf": "货架定位中文"},
  "cover": {"visual": "画面描述（中文）", "palette": "主色调（中文，如暗夜金、暖阳橙）", "composition": "构图（中文）", "title": "封面主标题（中文大字）", "tagline": "封面副标题（中文短句）"},
  "episodes": [
    {"number": 1, "event": "本集事件一句话（中文）", "emotion": "情绪词（中文）", "scenes": ["中文场1", "中文场2"], "hook": "结尾钩子（中文）"}
  ]
}`

const characterSchema = `{
  "characters": [
    {
      "name": "Full English Name (e.g. Ethan Parker)",
      "role": "protagonist|antagonist|support",
      "one_track": "单一动机",
      "contrast": "反差点",
      "signature": "标志性台词风格",
      "look": "外形一句",
      "card": ["人设要点1", "人设要点2"]
    }
  ]
}`

// 国内漫剧专用人物卡 schema：全中文名字。
const characterSchemaZH = `{
  "characters": [
    {
      "name": "中文全名（如：苏晓兰）",
      "role": "主角|反派|配角",
      "one_track": "单一动机（中文，≤20字）",
      "contrast": "反差点（中文，≤20字）",
      "signature": "标志性台词风格（中文，≤30字）",
      "look": "外形（中文一句，≤30字）",
      "card": ["人设要点1（中文）", "人设要点2（中文）"]
    }
  ]
}`

const jsonHardRule = `硬性规则：
1. 只输出一个合法 JSON 对象，从 { 开始到 } 结束。
2. 禁止 Markdown 代码围栏（禁止 ` + "```" + `）。
3. 禁止在 JSON 前后写任何说明、标题、注释。
4. 字符串内换行必须写成 \n，不要直接换行。
5. episodes 数组必须覆盖字幕稿中出现的每一集 Episode N（1,2,3,…）。严禁只给前几集写大纲，严禁跳号、严禁重复 number。
6. 每个 episode 的 event/emotion/hook 尽量短（各 ≤40 字），scenes 最多 2 条短句。
7. 必须依据字幕里的实际台词/情节提炼，禁止输出占位或拒答文案（如「待定剧名」「Untitled Series」「原稿缺失」「无法生成」「无内容」「空白」「Content Missing」）。
8. characters.name 必须是稳定英文全名（名+姓），全剧唯一，禁止同一人多个姓氏。`

// 国内漫剧专用硬性规则：全中文输出。
const jsonHardRuleZH = `硬性规则：
1. 只输出一个合法 JSON 对象，从 { 开始到 } 结束。
2. 禁止 Markdown 代码围栏（禁止 ` + "```" + `）。
3. 禁止在 JSON 前后写任何说明、标题、注释。
4. 字符串内换行必须写成 \n，不要直接换行。
5. episodes 数组必须覆盖字幕稿中出现的每一集 Episode N（1,2,3,…）。严禁只给前几集写大纲，严禁跳号、严禁重复 number。
6. 每个 episode 的 event/emotion/hook 尽量短（各 ≤40 字），scenes 最多 2 条短句。
7. 必须依据字幕里的实际台词/情节提炼，禁止输出占位或拒答文案。
8. 所有字段值**必须全部是中文**，禁止出现任何英文（name 必须是中文全名，如「苏晓兰」，禁止 Ethan / Parker 这类英文名；title 禁止 Untitled；cover.tagline 禁止英文 slogan）。
9. characters.name 必须稳定全剧唯一，禁止同一角色多个名字。`

func skillSnippet(skill, lang string) string {
	s := strings.TrimSpace(skill)
	if s == "" {
		return ""
	}
	// 中文 skill（麒麟 v3.3 系统提示词）约 1.5 万字，里面有场次格式、台词加粗、
	// 口语十律等硬指标，截断到 3500 会把格式手册全砍掉，必须给足。
	// 英文 shortflix skill 仍保持精简摘要，避免把模型带偏成散文。
	limit := 3500
	if lang == "zh" {
		limit = 20000
	}
	rs := []rune(s)
	if len(rs) > limit {
		s = string(rs[:limit]) + "\n…(skill truncated)"
	}
	return "【写作规范摘要】\n" + s
}

func schemaAndRules(lang string) (planS, charS, hardRule string) {
	if lang == "zh" {
		return planSchemaZH, characterSchemaZH, jsonHardRuleZH
	}
	return planSchema, characterSchema, jsonHardRule
}

func BuildPlanMessages(skill, transcript string, totalEpisodesHint int, lang string) []Message {
	planS, _, hardRule := schemaAndRules(lang)
	assistant := "你是海漫短剧策划助手。"
	if lang == "zh" {
		assistant = "你是海漫短剧中文编剧助手。所有输出必须是中文，禁止任何英文。"
	}
	system := strings.TrimSpace(strings.Join([]string{
		assistant,
		hardRule,
		"按下列 schema 输出全剧策划 JSON（episodes 数组覆盖全部集数）：",
		planS,
		skillSnippet(skill, lang),
	}, "\n\n"))
	user := "根据下列字幕稿生成策划 JSON。务必覆盖字幕中出现的每一集。\n\n" + transcript
	if lang == "zh" {
		user = "请严格依据下列中文字幕稿，用**全中文**生成策划 JSON。人物名、场名、集名全部写中文，禁止出现任何英文。\n\n" + user
	}
	if totalEpisodesHint > 1 {
		user = fmt.Sprintf(
			"【硬性要求】字幕稿中检测到约 %d 集的剧集标记，episodes 数组必须覆盖 Episode 1 到 Episode %d 的全部编号。\n"+
				"严禁跳过集号，严禁只给前几集写大纲。如果后面集的字幕被截断，请依据前序剧情和该集编号自行补充大纲一句话。\n\n"+
				"根据下列字幕稿生成策划 JSON。\n\n%s",
			totalEpisodesHint, totalEpisodesHint, transcript,
		)
		if lang == "zh" {
			user = "请用**全中文**输出，人物名、场次名、集事件全部中文，禁止任何英文。\n\n" + user
		}
	}
	return []Message{
		{Role: "system", Content: system},
		{Role: "user", Content: user},
	}
}

func BuildCharacterMessages(skill string, plan map[string]any, lang string) []Message {
	_, charS, hardRule := schemaAndRules(lang)
	assistant := "你是海漫短剧人物设定助手。"
	nameLockLine := "主角全名一旦确定，后续所有集必须沿用，禁止 Parker/Brooks 这类姓氏漂移。"
	if lang == "zh" {
		assistant = "你是海漫短剧中文人物设定助手。所有输出必须是中文。"
		nameLockLine = "主角全名一旦确定，后续所有集必须沿用，禁止中途改名。名字必须是纯中文，禁止英文名。"
	}
	system := strings.TrimSpace(strings.Join([]string{
		assistant,
		hardRule,
		"按下列 schema 输出人物卡 JSON：",
		charS,
		nameLockLine,
		skillSnippet(skill, lang),
	}, "\n\n"))
	raw, _ := json.Marshal(plan)
	if len(raw) > 120_000 {
		raw = raw[:120_000]
	}
	user := fmt.Sprintf("根据策划生成人物台词设定卡 JSON。\n\n【策划】\n%s", string(raw))
	if lang == "zh" {
		user = "请用**全中文**输出，所有 name 必须是中文全名（如「苏晓兰」），禁止任何英文名。\n\n" + user
	}
	return []Message{
		{Role: "system", Content: system},
		{Role: "user", Content: user},
	}
}

// EpisodePromptContext 单集写作上下文（人名锁定 + 结构化衔接）。
type EpisodePromptContext struct {
	NameLock     []string
	Continuity   string // ContinuityCard.Format()，短状态卡而非整集正文
	NextOutline  string
}

func BuildEpisodeMessages(skill string, plan map[string]any, episodes []map[string]any, ctx EpisodePromptContext, lang string) []Message {
	nums := make([]string, 0, len(episodes))
	for _, ep := range episodes {
		nums = append(nums, fmt.Sprint(ep["number"]))
	}
	onlyOne := len(episodes) == 1
	if lang == "zh" {
		stage := "【逐集正文】只输出**中文**剧本正文（非 JSON）。所有台词、动作说明、场次头、Cue 全用中文。"
		if onlyOne {
			n := nums[0]
			stage += fmt.Sprintf("本次只写 Episode %s 一集：第一行必须是 Episode %s，最后一行必须是 END OF EPISODE %s。", n, n, n) +
				"严禁输出下一集、上一集或其它集数；写完 END OF EPISODE 立即停止。"
		} else {
			stage += "每集以 Episode N 开头，以 END OF EPISODE N 结尾。" +
				"写完本批最后一集的 END OF EPISODE 立即停止，不要追加任何说明。"
		}
		stage += "\n连贯规则：" +
			"1) 用【衔接卡】接戏：优先延续 last_location / present 人物与 open beat；" +
			"若本集大纲要求换时换地，开场用一句【旁白】或新场次头标明（如「三天后」「翌日清晨」），不要无说明硬切；" +
			"2) 人物姓名必须严格使用【人物名锁定】列表里的中文全名，禁止中途改名、改字、加英文；" +
			"3) 台词与动作必须写完整，禁止半截句后直接 END OF EPISODE；" +
			"4) 场次头统一用 集号-场号 地点（内/外） （日/夜），示例：1-1 沈家客厅（内） 日；" +
			"5) 【下一集大纲】只用于本集结尾留钩，禁止提前写出下一集正文情节。"
		stage += "严禁输出：任何英文（人物名、场次名、道具名、标题全中文）、思考过程、<thinking>、交付说明、文件夹/Word 文件名、写作计划、自检清单等元信息。"
		// 占位大纲
		isPlaceholder := false
		for _, ep := range episodes {
			if v, _ := ep["_filled"].(bool); v {
				isPlaceholder = true
				break
			}
		}
		if isPlaceholder {
			stage += "\n\n【重要】本集的策划大纲是占位（因字幕被截断未覆盖到本集）。" +
				"请你根据【衔接卡】里的上一集结尾信息 + 同剧类型与人物性格，自由设计本集剧情走向。" +
				"大纲里的 event/hook 只是占位文字，忽略它，凭你对前序剧情的理解来推进故事。"
		}
		system := strings.TrimSpace(skillSnippet(skill, lang) + "\n\n" + stage)

		nameLock := ctx.NameLock
		if len(nameLock) == 0 {
			nameLock = lockedCharacterNames(plan)
		}
		slim := map[string]any{
			"title_cn":  plan["title_cn"],
			"logline":   plan["logline"],
			"name_lock": nameLock,
		}
		rawSlim, _ := json.Marshal(slim)
		var userContent string
		cont := strings.TrimSpace(ctx.Continuity)
		if cont == "" {
			cont = "(无衔接卡，本集为开篇)"
		}
		if onlyOne {
			epRaw, _ := json.Marshal(episodes[0])
			userContent = fmt.Sprintf("请用**全中文**写 Episode %s 一集。\n\n【剧作策划·精简版】\n%s\n\n【衔接卡】\n%s\n\n【本集大纲】\n%s",
				nums[0], string(rawSlim), cont, string(epRaw))
		} else {
			batchRaw, _ := json.Marshal(episodes)
			userContent = fmt.Sprintf("请用**全中文**写以下 %d 集的剧本。\n\n【剧作策划·精简版】\n%s\n\n【衔接卡】\n%s\n\n【待写集大纲】\n%s",
				len(episodes), string(rawSlim), cont, string(batchRaw))
		}
		return []Message{
			{Role: "system", Content: system},
			{Role: "user", Content: userContent},
		}
	}

	// —— 英文模式（shortflix 走这里，和之前完全一样）——
	stage := "【逐集正文】只输出英文剧本正文（非 JSON）。"
	if onlyOne {
		n := nums[0]
		stage += fmt.Sprintf("本次只写 Episode %s 一集：第一行必须是 Episode %s，最后一行必须是 END OF EPISODE %s。", n, n, n) +
			"严禁输出下一集、上一集或其它集数；写完 END OF EPISODE 立即停止。"
	} else {
		stage += "每集以 Episode N 开头，以 END OF EPISODE N 结尾。" +
			"写完本批最后一集的 END OF EPISODE 立即停止，不要追加任何说明。"
	}
	stage += "\n连贯规则：" +
		"1) 用【衔接卡】接戏：优先延续 last_location / present 人物与 open beat；" +
		"若本集大纲要求换时换地，开场用一句 CAPTION 或新场次头标明（如 LATER / NEXT DAY），不要无说明硬切；" +
		"2) 人物姓名必须严格使用【人物名锁定】列表，禁止改姓、改拼写；" +
		"3) 台词与动作必须写完整，禁止半截句后直接 END OF EPISODE；" +
		"4) 场次头用 集号-场号 LOCATION [INT.|EXT.] [DAY|NIGHT]；" +
		"5) 【下一集大纲】只用于本集结尾留钩，禁止提前写出下一集正文情节。"
	stage += "严禁输出：思考过程、<thinking>、交付说明、文件夹/Word 文件名、写作计划、自检清单、中文说明、Status/Writing Episodes 等元信息。"
	// 占位大纲（策划阶段被截断导致 LLM 漏写的集）：明确告诉 LLM 自由发挥
	isPlaceholder := false
	for _, ep := range episodes {
		if v, _ := ep["_filled"].(bool); v {
			isPlaceholder = true
			break
		}
	}
	if isPlaceholder {
		stage += "\n\n【重要】本集的策划大纲是占位（因字幕被截断未覆盖到本集）。" +
			"请你根据【衔接卡】里的上一集结尾信息 + 同剧类型与人物性格，自由设计本集剧情走向。" +
			"大纲里的 event/hook 只是占位文字，忽略它，凭你对前序剧情的理解来推进故事。"
	}
	system := strings.TrimSpace(skillSnippet(skill, lang) + "\n\n" + stage)

	nameLock := ctx.NameLock
	if len(nameLock) == 0 {
		nameLock = lockedCharacterNames(plan)
	}
	slim := map[string]any{
		"title_cn":  plan["title_cn"],
		"title_en":  plan["title_en"],
		"logline":   plan["logline"],
		"name_lock": nameLock,
		"episode":   episodes[0],
	}
	if !onlyOne {
		slim["batch"] = episodes
		delete(slim, "episode")
	}
	raw, _ := json.Marshal(slim)
	target := "Episode " + strings.Join(nums, ", Episode ")
	cont := strings.TrimSpace(ctx.Continuity)
	if cont == "" {
		cont = "(无，本集为开篇)"
	}
	next := strings.TrimSpace(ctx.NextOutline)
	if next == "" {
		next = "(未提供)"
	}
	user := fmt.Sprintf(
		"策划摘要：%s\n\n【人物名锁定】%s\n\n【衔接卡】\n%s\n\n【下一集大纲｜仅作钩子参考】%s\n\n本次只写：%s",
		string(raw),
		strings.Join(nameLock, ", "),
		cont,
		next,
		target,
	)
	return []Message{
		{Role: "system", Content: system},
		{Role: "user", Content: user},
	}
}

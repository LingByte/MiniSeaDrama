// Copyright (c) 2026 lingbyte. All rights reserved.

package pipeline

import (
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/LingByte/miniseadrama/internal/pipeline/jobs"
	"github.com/LingByte/miniseadrama/internal/pipeline/script"
)

// DomesticSkillPath points at the Chinese "麒麟AI短剧编剧工作流 v3.3" markdown.
func DomesticSkillPath() string {
	candidates := []string{
		filepath.Join(RepoRoot(), "guonei", "国内AI短剧编剧工作流skillsv1.0.md"),
		filepath.Join(RepoRoot(), "skills", "domestic", "国内AI短剧编剧工作流skillsv1.0.md"),
	}
	for _, p := range candidates {
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p
		}
	}
	return candidates[0]
}

// ExtractDomesticSkill 从麒麟AI工作流 md 中抽出「一、系统提示词（设一次）」段落。
// 从系统提示词标题开始，到「二、指令模板」之前结束。
func ExtractDomesticSkill(md string) string {
	startMark := "**一、系统提示词"
	endMark := "**二、指令模板"
	s := strings.Index(md, startMark)
	if s < 0 {
		return md
	}
	e := strings.Index(md[s:], endMark)
	if e < 0 {
		return md[s:]
	}
	return strings.TrimSpace(md[s : s+e])
}

// DomesticParams 校验 domestic 模式所需字段。
func DomesticParams(params map[string]any) error {
	tb64, _ := params["transcript_base64"].(string)
	txt := strings.TrimSpace(fmt.Sprint(params["transcript"]))
	tpath := strings.TrimSpace(fmt.Sprint(params["transcript_path"]))
	if tb64 == "" && txt == "" && tpath == "" {
		return fmt.Errorf("字幕内容不能为空（transcript / transcript_base64 / transcript_path 三选一）")
	}
	return nil
}

// RunDomesticPipeline 是 domestic 模式的 Runner 实现，签名 = jobs.Manager.Runner。
// 参数要求：title（可选，transcript_path 时从文件名取）、字幕来源三选一、llm（map[string]any）。
func RunDomesticPipeline(job *jobs.Job) (map[string]any, error) {
	if err := DomesticParams(job.Params); err != nil {
		return nil, err
	}
	title := strings.TrimSpace(fmt.Sprint(job.Params["title"]))

	// 字幕优先级：base64 > 明文 > transcript_path
	tb64, _ := job.Params["transcript_base64"].(string)
	txt := strings.TrimSpace(fmt.Sprint(job.Params["transcript"]))
	tpath := strings.TrimSpace(fmt.Sprint(job.Params["transcript_path"]))
	if tb64 != "" {
		b, err := base64.StdEncoding.DecodeString(tb64)
		if err != nil {
			return nil, fmt.Errorf("transcript_base64 解码失败: %w", err)
		}
		txt = string(b)
	}
	if txt == "" && tpath != "" {
		abs := filepath.Join(domesticRepoRoot(), filepath.FromSlash(tpath))
		b, err := os.ReadFile(abs)
		if err != nil {
			return nil, fmt.Errorf("读取字幕文件 %s: %w", tpath, err)
		}
		txt = string(b)
		// 允许 title 省略，从文件名兜底
		if title == "" {
			title = strings.TrimSuffix(filepath.Base(tpath), filepath.Ext(tpath))
		}
	}
	txt = strings.TrimSpace(txt)
	if txt == "" {
		return nil, fmt.Errorf("字幕内容为空")
	}
	if title == "" {
		return nil, fmt.Errorf("剧名不能为空")
	}


	skill := domesticSkill()

	llmCfg, _ := job.Params["llm"].(map[string]any)
	if llmCfg == nil {
		llmCfg = map[string]any{}
	}
	apiKey := strings.TrimSpace(fmt.Sprint(llmCfg["api_key"]))
	if apiKey == "" || apiKey == "<nil>" {
		return nil, fmt.Errorf("未配置模型 API Key，无法生成国内剧本")
	}

	workdir := filepath.Join(WorkDir(), SafeFilename(title, "drama"))
	outDir := filepath.Join(workdir, "output")
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return nil, fmt.Errorf("创建 output 目录: %w", err)
	}
	// 落原始字幕备查
	_ = os.WriteFile(filepath.Join(outDir, "transcript.txt"), []byte(txt), 0o644)

	// domestic 专用 stage 权重：prepare 5% · script 90% · done 5%
	domesticWeights := map[string]float64{
		"prepare": 0.05,
		"script":  0.90,
		"done":    0.05,
	}
	domesticCum := map[string]float64{}
	var acc float64
	for _, k := range []string{"prepare", "script", "done"} {
		domesticCum[k] = acc
		acc += domesticWeights[k]
	}
	domesticLabels := map[string]string{
		"prepare": "准备环境",
		"script":  "生成剧本",
		"done":    "收尾完成",
	}

	domesticState := map[string]any{
		"stage":       "prepare",
		"stage_label": domesticLabels["prepare"],
		"overall":     0.0,
		"title":       title,
	}
	var stateMu sync.Mutex
	progress := func(stage string, ratio float64, msg string, extra map[string]any) {
		stateMu.Lock()
		cum := domesticCum[stage]
		w := domesticWeights[stage]
		overall := cum + w*ratio
		if overall > 1 {
			overall = 1
		}
		domesticState["stage"] = stage
		domesticState["stage_label"] = domesticLabels[stage]
		domesticState["overall"] = overall
		if extra != nil {
			for k, v := range extra {
				domesticState[k] = v
			}
		}
		snapshot := map[string]any{}
		for k, v := range domesticState {
			snapshot[k] = v
		}
		stateMu.Unlock()
		job.Emit("domestic_progress", msg, map[string]any{
			"progress": snapshot,
		})
	}
	progress("prepare", 0.02, fmt.Sprintf("开始生成国内剧本《%s》，字幕 %d 字。", title, len(txt)), nil)

	temp := asFloat(llmCfg["temperature"])
	if temp == 0 {
		temp = 0.8
	}
	maxTokens := asInt(llmCfg["max_tokens"])
	if maxTokens <= 0 {
		maxTokens = 8192
	}
	timeoutSec := asInt(llmCfg["timeout"])
	if timeoutSec <= 0 {
		timeoutSec = 1200
	}
	batchSize := asInt(job.Params["batch_size"])
	if batchSize <= 0 {
		batchSize = 1
	}

	client, err := script.NewLLMClient(script.LLMConfig{
		BaseURL:     strOr(llmCfg["base_url"], "https://team.lingecho.com/v1"),
		APIKey:      apiKey,
		Model:       strOr(llmCfg["model"], "claude-opus-5.5特价"),
		Temperature: temp,
		MaxTokens:   maxTokens,
		Timeout:     time.Duration(timeoutSec) * time.Second,
	})
	if err != nil {
		return nil, fmt.Errorf("初始化 LLM: %w", err)
	}

	gen := &script.Generator{
		Client:    client,
		Skill:     skill,
		BatchSize: batchSize,
		Wait:      job.WaitIfPaused,
		Emit: func(eventType, message string, extra map[string]any) {
			if eventType == "script_progress" {
				batches := asInt(extra["batches"])
				batch := asInt(extra["batch"])
				ratio := 0.0
				if batches > 0 {
					ratio = float64(batch) / float64(batches)
				}
				progress("script", ratio, message, map[string]any{
					"script_batch": batch, "script_batches": batches, "current_episode": extra["episode"],
				})
				return
			}
			job.Emit(eventType, message, extra)
		},
	}

	result, err := gen.Generate(workdir, txt)
	if err != nil {
		return nil, fmt.Errorf("剧本生成: %w", err)
	}
	progress("done", 1, "国内剧本生成完成。", nil)

	var meta any
	if result != nil {
		meta = result["meta"]
	}
	return map[string]any{
		"mode":    "domestic",
		"workdir": workdir,
		"title":   title,
		"artifacts": []map[string]any{
			{"key": "script_md", "label": "剧本.md", "path": result["script_md"]},
			{"key": "script_docx", "label": "剧本.docx", "path": result["script_docx"]},
			{"key": "plan_json", "label": "策划方案 plan.json", "path": result["plan_json"]},
			{"key": "meta_json", "label": "设定要点.json", "path": result["meta_json"]},
		},
		"meta": meta,
	}, nil
}

// domesticSkill 读 domestic skill 文件并抽取系统提示词段落，带一次性缓存。
var domesticSkillOnce struct {
	done   bool
	cached string
}

func domesticSkill() string {
	if domesticSkillOnce.done {
		return domesticSkillOnce.cached
	}
	p := DomesticSkillPath()
	if b, err := os.ReadFile(p); err == nil {
		domesticSkillOnce.cached = ExtractDomesticSkill(string(b))
		domesticSkillOnce.done = true
		return domesticSkillOnce.cached
	}
	// 回退：用默认英文 skill + 一句说明（基本不会走到这）
	b, _ := os.ReadFile(SkillPath())
	domesticSkillOnce.cached = string(b)
	domesticSkillOnce.done = true
	return domesticSkillOnce.cached
}

// 供 Generate 前先判空、避免 Generator 读到英文 skill。
var _ = regexp.MustCompile(`.*`)

// repoRoot 向上找 go.mod 得到项目根目录，domestic.go 独立包不复用 handlers 的。
func domesticRepoRoot() string {
	if v, ok := os.LookupEnv("REPO_ROOT"); ok && v != "" {
		return v
	}
	cur, err := os.Getwd()
	if err != nil {
		return "."
	}
	for i := 0; i < 8; i++ {
		if _, err := os.Stat(filepath.Join(cur, "go.mod")); err == nil {
			return cur
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		cur = parent
	}
	return cur
}

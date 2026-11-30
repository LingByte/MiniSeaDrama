// 批量为数据库里的剧本补上动作段落的 △ 前缀，并重建 Word 写回对象存储。
// 已经带 △ 的集保持原样不动。
//
//	go run ./cmd/format-scripts -dry-run
//	go run ./cmd/format-scripts
package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/LingByte/miniseadrama/internal/configs"
	"github.com/LingByte/miniseadrama/internal/models"
	"github.com/LingByte/miniseadrama/internal/pipeline/script"
	"github.com/LingByte/miniseadrama/internal/scriptdata"
	pkgstorage "github.com/LingByte/miniseadrama/pkg/storage"
	"gorm.io/gorm"
)

func main() {
	dry := flag.Bool("dry-run", false, "只打印不写库")
	noDocx := flag.Bool("no-docx", false, "只改正文，不重建 Word")
	restore := flag.String("restore", "", "从备份 jsonl 还原 payload 与文件字段后退出")
	flag.Parse()

	_ = configs.LoadEnvFile(".env")
	_ = configs.LoadEnvFile("configs/.env")
	cfg, err := configs.Load("configs/config.yaml")
	if err != nil {
		fail("config: %v", err)
	}
	db, err := configs.InitDB(cfg.Database)
	if err != nil {
		fail("db: %v", err)
	}
	if err := initStorage(cfg); err != nil {
		fail("storage: %v", err)
	}

	var rows []models.AdminScript
	if err := db.Find(&rows).Error; err != nil {
		fail("list: %v", err)
	}

	if *restore != "" {
		if err := restoreBackup(db, *restore); err != nil {
			fail("restore: %v", err)
		}
		fmt.Println("restore done:", *restore)
		return
	}

	changedScripts, changedEps, addedTri, already := 0, 0, 0, 0
	backupPath := filepath.Join("data", fmt.Sprintf("backup-format-scripts-%s.jsonl", time.Now().Format("20060102-150405")))
	var backupFile *os.File
	defer func() {
		if backupFile != nil {
			backupFile.Close()
			fmt.Printf("备份原数据: %s\n", backupPath)
		}
	}()
	for i := range rows {
		row := &rows[i]
		payload := row.ToScript()
		eps, ok := payload["episodes"].([]any)
		if !ok || len(eps) == 0 {
			continue
		}
		title := firstString(payload["enTitle"], payload["title"], row.ScriptID)

		var parts []string
		scriptChanged := false
		for idx, raw := range eps {
			ep, _ := raw.(map[string]any)
			if ep == nil {
				continue
			}
			text, _ := ep["text"].(string)
			if strings.TrimSpace(text) == "" {
				continue
			}
			// 本来就有三角形的不改
			if strings.Contains(text, "△") {
				already++
				parts = append(parts, episodeBlock(idx+1, text))
				continue
			}
			next := scriptdata.PrefixActionTriangles(text)
			if next != text {
				addedTri += countNewTriangles(text, next)
				ep["text"] = next
				text = next
				scriptChanged = true
				changedEps++
			}
			parts = append(parts, episodeBlock(idx+1, text))
		}
		if !scriptChanged {
			continue
		}
		changedScripts++
		fmt.Printf("%s  %-28s 集数=%d\n", row.ScriptID, truncate(title, 28), len(eps))
		if *dry {
			continue
		}

		newPayload, err := json.Marshal(payload)
		if err != nil {
			fmt.Fprintf(os.Stderr, "marshal %s: %v\n", row.ScriptID, err)
			continue
		}
		if backupFile == nil {
			backupFile, err = os.Create(backupPath)
			if err != nil {
				fail("backup: %v", err)
			}
		}
		if rec, err := json.Marshal(map[string]any{
			"script_id": row.ScriptID, "payload": row.Payload,
			"file_name": row.FileName, "file_path": row.FilePath, "file_size": row.FileSize,
		}); err == nil {
			backupFile.Write(append(rec, '\n'))
		}
		updates := map[string]any{"payload": string(newPayload)}

		if !*noDocx {
			data, size, err := buildDocx(title, parts)
			if err != nil {
				fmt.Fprintf(os.Stderr, "docx %s: %v\n", row.ScriptID, err)
				continue
			}
			key := row.FilePath
			if key == "" {
				key = pkgstorage.ObjectKey("scripts", safeID(row.ScriptID),
					fmt.Sprintf("%d_%s.docx", time.Now().Unix(), safeID(title)))
			}
			if err := pkgstorage.PutBytes(key, data); err != nil {
				fmt.Fprintf(os.Stderr, "upload %s: %v\n", row.ScriptID, err)
				continue
			}
			updates["file_name"] = title + ".docx"
			updates["file_size"] = size
			updates["file_path"] = key
		}

		if err := db.Model(&models.AdminScript{}).Where("script_id = ?", row.ScriptID).
			Updates(updates).Error; err != nil {
			fmt.Fprintf(os.Stderr, "update %s: %v\n", row.ScriptID, err)
			continue
		}
	}
	fmt.Printf("done 剧本改动=%d 集改动=%d 新增△=%d 已带△跳过=%d dry=%v\n",
		changedScripts, changedEps, addedTri, already, *dry)
}

func restoreBackup(db *gorm.DB, path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 1<<20), 64<<20)
	n := 0
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var rec struct {
			ScriptID string `json:"script_id"`
			Payload  string `json:"payload"`
			FileName string `json:"file_name"`
			FilePath string `json:"file_path"`
			FileSize int64  `json:"file_size"`
		}
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			return fmt.Errorf("line %d: %w", n+1, err)
		}
		if err := db.Model(&models.AdminScript{}).Where("script_id = ?", rec.ScriptID).
			Updates(map[string]any{
				"payload":   rec.Payload,
				"file_name": rec.FileName,
				"file_path": rec.FilePath,
				"file_size": rec.FileSize,
			}).Error; err != nil {
			return err
		}
		n++
	}
	fmt.Printf("restored %d rows\n", n)
	return sc.Err()
}

func initStorage(cfg *configs.Config) error {
	displayTTL, _ := time.ParseDuration(cfg.Storage.DisplayURLTTL)
	downloadTTL, _ := time.ParseDuration(cfg.Storage.DownloadURLTTL)
	secret := []byte(strings.TrimSpace(cfg.Storage.SignSecret))
	if len(secret) == 0 {
		secret = []byte(cfg.JWT.Secret)
	}
	return pkgstorage.Init(
		cfg.Storage.Driver, cfg.Storage.Root, cfg.Storage.Region,
		cfg.Storage.Endpoint, cfg.Storage.AccessKey, cfg.Storage.SecretKey,
		cfg.Storage.PublicURLBase, cfg.Storage.MaxFileSize,
		pkgstorage.InitOptions{
			SignSecret:  secret,
			DisplayTTL:  displayTTL,
			DownloadTTL: downloadTTL,
			Private:     cfg.Storage.Private,
		},
	)
}

func buildDocx(title string, parts []string) ([]byte, int64, error) {
	tmp := filepath.Join(os.TempDir(), fmt.Sprintf("fmt-%d.docx", time.Now().UnixNano()))
	if err := script.WriteScriptDocx(tmp, title, parts); err != nil {
		return nil, 0, err
	}
	defer os.Remove(tmp)
	data, err := os.ReadFile(tmp)
	if err != nil {
		return nil, 0, err
	}
	return data, int64(len(data)), nil
}

func episodeBlock(n int, text string) string {
	if strings.Contains(text, fmt.Sprintf("Episode %d", n)) {
		return text
	}
	return fmt.Sprintf("Episode %d\n\n%s", n, text)
}

func countNewTriangles(before, after string) int {
	return strings.Count(after, "△") - strings.Count(before, "△")
}

func firstString(vals ...any) string {
	for _, v := range vals {
		if s, ok := v.(string); ok && strings.TrimSpace(s) != "" {
			return strings.TrimSpace(s)
		}
	}
	return "Untitled"
}

func safeID(s string) string {
	var b bytes.Buffer
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_':
			b.WriteRune(r)
		}
	}
	if b.Len() == 0 {
		return "script"
	}
	return b.String()
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

func fail(format string, args ...any) {
	fmt.Fprintf(os.Stderr, format+"\n", args...)
	os.Exit(1)
}

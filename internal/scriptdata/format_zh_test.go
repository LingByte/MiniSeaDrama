package scriptdata

import (
	"strings"
	"testing"
)

// 麒麟中文体例：只有动作/环境描述行加 △，台词、场次头、道具行、集标题、结尾都不能加。
func TestPrefixActionTrianglesChinese(t *testing.T) {
	raw := `# 第6集《当街验肉》

[6]-[1] [日] [外] [县农贸市场·陈记卤味摊前]

道具：卤味玻璃柜、酱肘子、案板

出场人物：陈秀兰、王金花

早市正旺。陈秀兰掀开玻璃柜，卤香涌出来。

王金花（隔着人群指过来，扯着嗓子嚷）：**都别买啊！她这肉有问题！**

陈秀兰（一愣，语气还算客气）：**王姐，话可不能乱说。**

排队的人停住了，有人把掏出来的钱又收了回去。

赵桂兰旁白：**孩子饿不饿，我一眼就看得出。**

1-2 沈家客厅（内） 夜

她愣住了。

全剧完。`

	out := PrefixActionTriangles(raw)
	lines := strings.Split(out, "\n")

	mustNotTriangle := []string{
		"王金花（隔着人群指过来，扯着嗓子嚷）：**都别买啊！她这肉有问题！**",
		"陈秀兰（一愣，语气还算客气）：**王姐，话可不能乱说。**",
		"赵桂兰旁白：**孩子饿不饿，我一眼就看得出。**",
		"道具：卤味玻璃柜、酱肘子、案板",
		"出场人物：陈秀兰、王金花",
		"[6]-[1] [日] [外] [县农贸市场·陈记卤味摊前]",
		"1-2 沈家客厅（内） 夜",
		"全剧完。",
	}
	for _, want := range mustNotTriangle {
		found := false
		for _, l := range lines {
			if strings.TrimSpace(l) == want {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("该行被误改（应原样保留，不挂 △）：%q\n实际输出：\n%s", want, out)
		}
	}

	mustTriangle := []string{
		"早市正旺。陈秀兰掀开玻璃柜，卤香涌出来。",
		"排队的人停住了，有人把掏出来的钱又收了回去。",
		"她愣住了。",
	}
	for _, want := range mustTriangle {
		found := false
		for _, l := range lines {
			if strings.TrimSpace(l) == "△ "+want {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("动作行应加 △：%q\n实际输出：\n%s", want, out)
		}
	}
}

// 幂等：已带 △ 的行不应重复加。
func TestPrefixActionTrianglesChineseIdempotent(t *testing.T) {
	raw := "△ 灯光昏黄。\n\n苏晓兰（小声）：**奶奶。**"
	out := PrefixActionTriangles(raw)
	if strings.Count(out, "△") != 1 {
		t.Fatalf("△ 被重复添加：%q", out)
	}
}

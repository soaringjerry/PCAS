package secretary

import (
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/workspace"
)

// Positive evidence of a greeting or an emotional reaction is required.
// Ambiguous statements, commands and follow-ups keep the ordinary recall path.
var socialGreeting = regexp.MustCompile(`^(早安|早上好|晚安|午安|早呀|早啊|你好呀?|嗨|哈喽|谢谢你?|辛苦了|哈哈+|嘿嘿+|hi|hello|thanks|good morning|good night)[！!，,。~～. ]*$`)
var socialReaction = regexp.MustCompile(`^(笑死我了|哈哈+|太好笑了|累死我了|好累啊)|(?:麻了|累瘫了|笑死了|困死了|好开心)[！!。~～. ]*$`)
var factualCue = regexp.MustCompile(`[?？@＠\p{N}\p{Sc}]|查|找|搜|记|帮|请|提醒|安排|待办|订单|任务|计划|告诉|看看|打开|发给|说明|说过|提过|回忆|之前|以前|上次|刚才|继续|那个|这个|刚刚|上面|接着|然后|还有|展开|什么|为何|为什么|多少|哪|谁|怎么|吗|呢|是否|时间|日期|昨天|今天|明天|星期|周[一二三四五六日天]|[零一二三四五六七八九十]+[年月日号点]|钱|元|块|美元|邮件|https?://|\b(when|what|where|who|why|how|remember|recall|search|find|check|look|show|continue|today|yesterday|tomorrow|dollars?)\b`)

func IsCasualFastPath(req workspace.DeskTurnRequest, c *Context) bool {
	if c == nil || req.ThingID != nil || len(req.Attachments) > 0 || req.SmokeID != "" || c.Tier == "heavy" || c.Plan.Time != nil || len(c.Plan.Natures) > 0 || c.Plan.Recall {
		return false
	}
	text := strings.ToLower(strings.TrimSpace(req.Text))
	if text == "" || utf8.RuneCountInString(text) > 48 || factualCue.MatchString(text) || memory.ContextDependent(text) {
		return false
	}
	if !socialGreeting.MatchString(text) && !socialReaction.MatchString(text) {
		return false
	}
	mentions := func(name string) bool {
		name = strings.ToLower(strings.TrimSpace(name))
		return name != "" && strings.Contains(text, name)
	}
	for _, items := range [][]workspace.Item{c.Projects, c.Tasks} {
		for _, item := range items {
			if mentions(item.Title) {
				return false
			}
		}
	}
	for _, group := range c.Use.Index {
		if mentions(group.Name) {
			return false
		}
	}
	return true
}

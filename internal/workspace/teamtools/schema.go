package teamtools

import "github.com/soaringjerry/PCAS/internal/ai"

// withReasonParam injects the always-on required "reason" parameter into every
// tool schema so the model states why each memory lookup, external fetch, or
// sub-agent invocation is necessary for traceability and micro-CoT clarity.
func withReasonParam(params map[string]any, example string) map[string]any {
	if params == nil {
		params = map[string]any{"type": "object"}
	}
	props, ok := params["properties"].(map[string]any)
	if !ok || props == nil {
		props = map[string]any{}
		params["properties"] = props
	}
	props["reason"] = map[string]any{
		"type":        "string",
		"description": "必填备注（10-30字）：简短说明本步为何必须调用此工具或子代理（例如：" + example + "）。",
	}
	req, _ := params["required"].([]string)
	hasReason := false
	for _, r := range req {
		if r == "reason" {
			hasReason = true
			break
		}
	}
	if !hasReason {
		params["required"] = append(req, "reason")
	}
	return params
}

// Tools returns the curated set of team specialist tools enabled for this session.
func (s *Session) Tools() []ai.ToolDef {
	if s == nil || s.cfg.Deps.Store == nil {
		return nil
	}
	defs := []ai.ToolDef{
		{Name: "archivist_read_persona", Description: "【司卷】读取有据可查的画像或即时统计。偏好、盲点、决策与兴趣分析可用，引用返回的 M*/S*。", Parameters: withReasonParam(nil, "核对偏好与实际投入的证据")},
		{
			Name:        "archivist_read_evidence",
			Description: "【司卷·档案官】顺着指针读取完整原文。传入任意记忆短别名（如 M12）或来源短别名（如 S3），即可直接翻开它背后的完整原始邮件、聊天记录、附件正文及同线程上下文（不受初始摘要 900 字截断限制）。当记忆里缺少商品明细、运单号、精确日期或上下文限定时，优先调用此工具核对原文。",
			Parameters: withReasonParam(map[string]any{
				"type": "object",
				"properties": map[string]any{
					"ref": map[string]any{
						"type":        "string",
						"description": "已出现在上下文或前序工具结果中的短别名，如 M12 或 S3。",
					},
					"query": map[string]any{
						"type":        "string",
						"description": "可选：若原文很长，指定需要重点居中查看的关键词（如商品名、订单号、发货）。",
					},
				},
				"required": []string{"ref"},
			}, "核对 M12 原文里的订单号、商品名或精确日期"),
		},
		{
			Name:        "archivist_search_memories",
			Description: "【司卷·档案官】按新关键词、分组、时间范围再次深入检索记忆库，返回带 M* 别名与来源标题的记忆列表（可继续用 archivist_read_evidence 翻原文）。",
			Parameters: withReasonParam(map[string]any{
				"type": "object",
				"properties": map[string]any{
					"query": map[string]any{
						"type":        "string",
						"description": "检索关键词或短句（建议换用同义词、英文商家名、订单号、商品名等）。",
					},
					"group": map[string]any{
						"type":        "string",
						"description": "可选：限定分组编号（如 G3）或分组名称（如 邮箱、物流配送）。",
					},
					"from": map[string]any{
						"type":        "string",
						"description": "可选：起始日期 YYYY-MM-DD。",
					},
					"to": map[string]any{
						"type":        "string",
						"description": "可选：结束日期 YYYY-MM-DD。",
					},
					"include_retired": map[string]any{
						"type":        "boolean",
						"description": "可选：是否包含历史已被替代/归档的旧记忆（查历史变化时可设 true）。",
					},
					"limit": map[string]any{
						"type":        "integer",
						"description": "返回条数上限（默认 10，最大 18）。",
					},
				},
				"required": []string{"query"},
			}, "初始上下文未覆盖，换用英文品牌名检索相关记忆"),
		},
		{
			Name:        "archivist_browse_group",
			Description: "【司卷·档案官】直接翻阅某个记忆分组（如 邮箱、物流配送、成人用品信息、或目录中的 G*）里最新的记忆条目，可附带筛选关键词。",
			Parameters: withReasonParam(map[string]any{
				"type": "object",
				"properties": map[string]any{
					"group": map[string]any{
						"type":        "string",
						"description": "分组编号（如 G5）或分组名称（如 邮箱、订单、物流配送）。",
					},
					"query": map[string]any{
						"type":        "string",
						"description": "可选：在组内按关键词过滤。",
					},
					"limit": map[string]any{
						"type":        "integer",
						"description": "返回条数上限（默认 12，最大 24）。",
					},
				},
				"required": []string{"group"},
			}, "直接翻看「物流配送」分组核对最近记录"),
		},
		{
			Name:        "archivist_search_sources",
			Description: "【司卷·档案官】直接在原始资料库（邮件全文、对话记录、附件解析文本）中做全文搜索，即使后台尚未抽取成记忆或摘要漏掉了商品明细/运单号也能直接找到原件，返回带 S* 别名的原文片段。",
			Parameters: withReasonParam(map[string]any{
				"type": "object",
				"properties": map[string]any{
					"query": map[string]any{
						"type":        "string",
						"description": "要搜的关键词（空格分隔多词，如订单号、商家名、商品名、发货、shipped）。",
					},
					"connector": map[string]any{
						"type":        "string",
						"description": "可选：限定来源通道，如 gmail、email-import、telegram、desk、file-import、attachment-text、archive-attachment。留空搜全部。",
					},
					"limit": map[string]any{
						"type":        "integer",
						"description": "返回条数上限（默认 5，最大 8）。",
					},
				},
				"required": []string{"query"},
			}, "记忆摘要缺少明细，全文搜原始邮件确认运单号"),
		},
		{
			Name:        "archivist_scan_sources",
			Description: "【司卷·档案官全库盘点】低体积、高覆盖跨渠道盘点（一次最多扫 50 条目录摘要并给出全库各渠道精确命中数 + 自动标出促销/推广邮件）。适合统计次数/排名、排查截图与附件（传 connector=\"files\"）、核对渠道覆盖及定位具体文件名与日期。",
			Parameters: withReasonParam(map[string]any{
				"type": "object",
				"properties": map[string]any{
					"query": map[string]any{
						"type":        "string",
						"description": "可选：盘点关键词（空格分隔多词，按命中词数与时间排序；查全部截图/文件时可留空并设 connector=\"files\"）。",
					},
					"connector": map[string]any{
						"type":        "string",
						"description": "可选：留空扫全部渠道；填 \"files\" 专门盘点所有上传图片/截图/PDF/导入文件/邮件附件；或指定 gmail、archive-records 等。",
					},
					"from": map[string]any{
						"type":        "string",
						"description": "可选：起始日期 YYYY-MM-DD。",
					},
					"to": map[string]any{
						"type":        "string",
						"description": "可选：结束日期 YYYY-MM-DD。",
					},
					"limit": map[string]any{
						"type":        "integer",
						"description": "返回摘要条数上限（默认 30，最大 50）。",
					},
				},
			}, "跨全库渠道盘点历史记录并剔除促销邮件"),
		},
	}
	if _, ok := s.cfg.Deps.Store.(GraphInvestigator); ok {
		defs = append(defs, ai.ToolDef{
			Name:        "archivist_investigate_graph",
			Description: "【司卷·关系图谱侦查】在全库关系图谱上做多跳关系排查与情报分析：支持三种模式 neighborhood（查某人/机构/项目的 1-2 跳全库关联网络、有向关系边与邮箱/线程标识）、path（查两个实体之间的最短关系链及隐藏语义暗线相似度）、insights（查看系统已发现并附带统计证据链的言行背离/断联到期/跨界暗桥/时间共振洞察）。",
			Parameters: withReasonParam(map[string]any{
				"type": "object",
				"properties": map[string]any{
					"mode": map[string]any{
						"type":        "string",
						"enum":        []string{"neighborhood", "path", "insights"},
						"description": "侦查模式：neighborhood=查单实体 1-2 跳全库邻域，path=查两实体间最短路径与语义暗桥，insights=查看图谱侦探洞察。",
					},
					"entity": map[string]any{
						"type":        "string",
						"description": "实体名称、别名或图谱键（neighborhood 模式下为焦点实体；path 模式下为起点实体；insights 模式下可选按实体筛选）。",
					},
					"target": map[string]any{
						"type":        "string",
						"description": "path 模式下必填：终点实体名称、别名或图谱键。",
					},
					"hops": map[string]any{
						"type":        "integer",
						"description": "neighborhood 模式下可选：跳数 1 或 2（默认 2）。",
					},
				},
				"required": []string{"mode"},
			}, "排查人物与机构/项目之间的多跳隐藏关系或侦探洞察"),
		})
	}
	defs = append(defs, []ai.ToolDef{
		{
			Name:        "scout_check_gmail",
			Description: "【驿使·情报与外联】核查用户 Gmail 邮箱（严格只读）。默认先查本地已同步邮件；当 sync_now=true 或本地没找到且用户提到新邮件/查邮箱时，实时连线 Gmail API 拉取最新/匹配邮件入库并返回主题、发件人、日期与正文摘要（带 S* 别名，可用 archivist_read_evidence 读全文）。",
			Parameters: withReasonParam(map[string]any{
				"type": "object",
				"properties": map[string]any{
					"query": map[string]any{
						"type":        "string",
						"description": "可选：Gmail 搜索词或关键词（支持 Gmail 语法如 newer_than:14d、from:xxx、order OR shipped OR 发货 OR 订单；留空查最近邮件）。",
					},
					"sync_now": map[string]any{
						"type":        "boolean",
						"description": "是否实时连线 Gmail 拉取最新邮件。用户说“新下单的/看看邮箱”或本地没搜到时设为 true。",
					},
					"max_results": map[string]any{
						"type":        "integer",
						"description": "最多拉取/返回封数（默认 10，实时拉取上限 20）。",
					},
				},
			}, "本地未查到新订单，实时只读拉取近14天Gmail"),
		},
		{
			Name:        "butler_check_schedule",
			Description: "【度支·管家与日程】查询指定日期范围内的待办排期、记忆期限、外部日历事件、日程冲突雷达及未定日期。",
			Parameters: withReasonParam(map[string]any{
				"type": "object",
				"properties": map[string]any{
					"from": map[string]any{
						"type":        "string",
						"description": "起始日期 YYYY-MM-DD（默认今天）。",
					},
					"to": map[string]any{
						"type":        "string",
						"description": "结束日期 YYYY-MM-DD（默认 7 天后，最多跨度 60 天）。",
					},
				},
			}, "核对下周日程安排与是否存在时间冲突"),
		},
		{
			Name:        "butler_check_context",
			Description: "【度支·管家与日程】查看用户最近的地理围栏/位置动态信号、当前活跃的主动建议，以及系统今日/近7天模型调用花费与近期单轮对话成本概览。",
			Parameters: withReasonParam(map[string]any{
				"type":       "object",
				"properties": map[string]any{},
			}, "查看近期定位围栏信号与待处理主动建议"),
		},
		{
			Name:        "shopkeeper_inspect",
			Description: "【项目掌门】同步向某个项目的掌门人调取该项目完整现状：项目交接结论/卡点/下一步、未完成待办、关联文件及最新文档正文摘要。",
			Parameters: withReasonParam(map[string]any{
				"type": "object",
				"properties": map[string]any{
					"project": map[string]any{
						"type":        "string",
						"description": "项目短别名（如 P1）或项目名称关键词。",
					},
				},
				"required": []string{"project"},
			}, "调取该项目最新交接结论、卡点与关联文档"),
		},
	}...)
	if s.cfg.AllowWebSearch {
		if s.cfg.Deps.WebSearch != nil && (s.cfg.Deps.HasWeb == nil || s.cfg.Deps.HasWeb()) {
			defs = append(defs, ai.ToolDef{
				Name:        "scout_web_search",
				Description: "【驿使·情报与外联】调用联网搜索引擎查公开实时信息（商品发售/物流政策/新闻/文档/价格等）。严禁把用户姓名、单号、电话、住址等私密信息放进搜索词。",
				Parameters: withReasonParam(map[string]any{
					"type": "object",
					"properties": map[string]any{
						"query": map[string]any{
							"type":        "string",
							"description": "仅包含公开信息的检索词。",
						},
					},
					"required": []string{"query"},
				}, "查证最新公开政策、价格或官方说明"),
			})
		}
		defs = append(defs, ai.ToolDef{
			Name:        "scout_fetch_webpage",
			Description: "【驿使·公开网页实时读取】安全只读抓取并提取指定公开 HTTP(S) 网页的正文文本（适用于用户提到的公开网址、用户自己的公开个人主页如 about.xxx、公开文档或搜索结果页）。严禁在 URL 中拼接私密个人数据，且回答时须区分「网页当前实时内容」与「历史档案/截图」。",
			Parameters: withReasonParam(map[string]any{
				"type": "object",
				"properties": map[string]any{
					"url": map[string]any{
						"type":        "string",
						"description": "完整的公开 http:// 或 https:// 网址。",
					},
					"query": map[string]any{
						"type":        "string",
						"description": "可选：若网页较长，指定需居中聚焦读取的关键词（如 flights、about、pricing）。",
					},
				},
				"required": []string{"url"},
			}, "读取用户提到的公开网页获取实时正文"),
		})
	}
	if s.cfg.AllowConsult && s.cfg.Deps.Gateway != nil {
		defs = append(defs,
			ai.ToolDef{
				Name:        "archivist_deep_research",
				Description: "【司卷·档案官深度查证】跨多份邮件、历史行程或完整时间线查询时优先调用。一次检索记忆和原件，默认直接返回渠道统计、含疑似促销标记的目录、记忆和原文片段，可按 M*/S* 编号回查。",
				Parameters: withReasonParam(map[string]any{
					"type": "object",
					"properties": map[string]any{
						"question": map[string]any{
							"type":        "string",
							"description": "要请司卷彻底查清的问题（如：我坐过 AirAsia 去过哪些地方、航班日期与订单号）。",
						},
						"queries": map[string]any{
							"type":        "array",
							"items":       map[string]any{"type": "string"},
							"description": "1 到 4 个检索关键词（建议同时给英文品牌名、中文别名或核心词，如 [\"AirAsia\", \"亚航\", \"航班\"]）。",
						},
						"group": map[string]any{
							"type":        "string",
							"description": "可选：限定记忆分组编号（如 G3）或分组名称。",
						},
						"synthesize": map[string]any{
							"type":        "boolean",
							"default":     false,
							"description": "可选：仅在需要司卷另调后台模型交叉研判并撰写报告时设为 true（额外耗时）。",
						},
						"include_sources": map[string]any{
							"type":        "boolean",
							"description": "可选：是否同时全文搜索原始邮件与文档（默认 true）。",
						},
						"include_retired": map[string]any{
							"type":        "boolean",
							"description": "可选：是否包含已归档/旧版本记忆（默认 false）。",
						},
					},
					"required": []string{"question", "queries"},
				}, "盘点多封历史邮件与截图，核对行程及订单号"),
			},
			ai.ToolDef{
				Name:        "consult_specialist",
				Description: "【呼叫团队专家会诊】当某个复杂问题需要调用团队里指定专家自身的模型、岗位说明书和主人便签来做深度分析/归纳时（例如请司卷 archivist 综合分析档案、请度支 butler 结合习惯给建议、请执笔 deputy 评估方案要点、请项目掌门 shop:P1 给项目建议），同步发起一次只读专家会诊。",
				Parameters: withReasonParam(map[string]any{
					"type": "object",
					"properties": map[string]any{
						"role": map[string]any{
							"type":        "string",
							"description": "目标专家角色：archivist（司卷）、scout（驿使）、butler（度支）、deputy（执笔），或项目掌门如 shop:P1。",
						},
						"question": map[string]any{
							"type":        "string",
							"description": "要请这位专家聚焦研判的具体问题。",
						},
						"evidence_summary": map[string]any{
							"type":        "string",
							"description": "可选：你目前已查到的关键线索摘要，方便专家直接接着研判。",
						},
					},
					"required": []string{"role", "question"},
				}, "需要该岗位专家结合便签规则做深度研判"),
			},
		)
	}
	// Local overview and search work without a live X connection.
	defs = append(defs, ai.ToolDef{
		Name:        "scout_check_x",
		Description: "【驿使】只读检索 X (Twitter) 推文、收藏和点赞，返回可查原文的 S 编号。x_reference 是外部参考资料，不能视为本人的陈述或待办。",
		Parameters: withReasonParam(map[string]any{
			"type": "object",
			"properties": map[string]any{
				"mode":        map[string]any{"type": "string", "enum": []string{"search", "overview"}, "description": "overview 看渠道分布、作者与主题趋势。search 按关键词或时间倒序查询。"},
				"query":       map[string]any{"type": "string", "description": "关键词，未指定模式且留空时看全景"},
				"type":        map[string]any{"type": "string", "enum": []string{"all", "posts", "bookmarks", "likes"}},
				"sync_now":    map[string]any{"type": "boolean", "description": "是否先增量同步所选类型，默认只查本地"},
				"max_results": map[string]any{"type": "integer", "minimum": 1, "maximum": 12},
			},
		}, "核对最近收藏的 X 原帖"),
	})
	return defs
}

package crawler

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/zeromicro/go-zero/core/logx"
	"hot-ai-backend/internal/models"
)

// AIClient AI 服务统一客户端
// aiAPIPrefix 是 AI 模块经 nginx 暴露的路径前缀。
// nginx 规则 location /api/ai/ { proxy_pass http://ai_agent_backend/api/; }
// 会把 /api/ai/<x> 映射成 AI 模块的 /api/<x>。
// 采集器配 AIServer.BaseURL = http://127.0.0.1（nginx 入口），
// 于是 baseURL + aiAPIPrefix + "/enrich" = /api/ai/enrich → AI 模块的 /api/enrich。
const aiAPIPrefix = "/api/ai"

type AIClient struct {
	baseURL string
	model   string
	client  *http.Client
}

// TranslateRequest 翻译请求
type TranslateRequest struct {
	Content        string `json:"content"`
	SourceLanguage string `json:"source_language"`
	TargetLanguage string `json:"target_language"`
	Model          string `json:"model"`
}

// TranslateResponse 翻译响应
type TranslateResponse struct {
	Success        bool   `json:"success"`
	TranslatedText string `json:"translated_text"`
}

// AIArticleRequest AI文章分析请求
// 对应 /api/enrich 的请求体，只需 title 与 content；
// model 仅供旧的 /api/ai-article 使用，新接口会忽略它，故不填充。
type AIArticleRequest struct {
	Title   string `json:"title"`
	Content string `json:"content"`
	Model   string `json:"model,omitempty"`
	// Professions 职业名清单（可选）—— 让模型顺带输出「本文影响哪些职业」
	Professions []string `json:"professions,omitempty"`
	// Tools 候选工具清单（可选）—— 采集器从 tools 表查的在线工具，模型从中选 0–3 个
	// 与本文相关的工具输出 related_tool_slugs。缺省不传 → agent 返回 []。
	Tools []AIToolRef `json:"tools,omitempty"`
}

// AIToolRef enrich 的候选工具引用（/api/enrich 请求 tools 元素，与 agent 入参对齐）。
type AIToolRef struct {
	Slug    string   `json:"slug"`
	Name    string   `json:"name"`
	Aliases []string `json:"aliases,omitempty"`
}

// AIArticleResponse AI文章分析响应
// 对应 /api/enrich 统一契约里 data 字段的内容。
type AIArticleResponse struct {
	Category         string   `json:"category"`           // 分类结果：动态/学习/工具/职业
	Confidence       float64  `json:"confidence"`         // 置信度 (0-1)
	Reason           string   `json:"reason"`             // 分类理由
	IsAIRelated      bool     `json:"is_ai_related"`      // 是否AI相关内容
	AIDirectness     string   `json:"ai_directness"`      // AI相关度：direct/indirect/unrelated
	AIRelevanceScore float64  `json:"ai_relevance_score"` // AI相关性评分 (0-1)
	DepthLevel       string   `json:"depth_level"`        // 深度等级：surface/technical/research
	DepthScore       float64  `json:"depth_score"`        // 深度评分 (0-1)
	KeyPoints        []string `json:"key_points"`         // 核心要点列表
	Summary          string   `json:"summary"`            // 文章摘要
	Keywords         []string `json:"keywords"`           // 关键词列表
	Model            string   `json:"model"`
	// ProfessionImpacts 受影响的职业与相关度
	ProfessionImpacts []models.ProfessionImpact `json:"profession_impacts"`
	// RelatedToolSlugs 本文相关的工具 slug（0–3，agent 已归一到候选规范 slug；缺省/非法为 []）
	RelatedToolSlugs []string `json:"related_tool_slugs"`
}

// AIEnrichEnvelope /api/enrich 的统一契约信封 {code, message, data}
//
// 注意：/api/enrich 出错时 HTTP 状态码仍是 200，错误码在 code 字段里，
// 所以调用方必须先判 code 再取 data。
type AIEnrichEnvelope struct {
	Code    int                `json:"code"`
	Message string             `json:"message"`
	Data    *AIArticleResponse `json:"data"`
}

// defaultAITimeout AI 请求的默认超时。
const defaultAITimeout = 120 * time.Second

// NewAIClient 创建 AI 服务统一客户端
func NewAIClient(baseURL string) *AIClient {
	return NewAIClientWithTimeout(baseURL, defaultAITimeout)
}

// NewAIClientWithTimeout 创建带自定义超时的 AI 服务统一客户端。
//
// 用途：一次性补译长文（cmd/retranslate）。AI 模块对长文会切块翻译
// （最多 31 块、块级并发 5），一次请求可能跑好几分钟，采集主链路的
// 120 秒超时不够用。采集主链路继续用 NewAIClient，行为不变。
//
// 注意：请求实际还受 nginx 的 proxy_read_timeout 限制（/api/ai/ 是 180s），
// 客户端超时再大也突破不了那一层。
func NewAIClientWithTimeout(baseURL string, timeout time.Duration) *AIClient {
	return &AIClient{
		baseURL: baseURL,
		model:   "glm",
		client: &http.Client{
			Timeout: timeout,
		},
	}
}

// SetModel 设置模型
func (c *AIClient) SetModel(model string) {
	c.model = model
}

// doRequest 统一请求方法
func (c *AIClient) doRequest(ctx context.Context, endpoint string, reqBody interface{}, respBody interface{}) error {
	jsonData, err := json.Marshal(reqBody)
	if err != nil {
		return fmt.Errorf("序列化请求失败: %w", err)
	}

	httpReq, err := http.NewRequestWithContext(ctx, "POST", c.baseURL+endpoint, bytes.NewBuffer(jsonData))
	if err != nil {
		return fmt.Errorf("创建请求失败: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")

	resp, err := c.client.Do(httpReq)
	if err != nil {
		return fmt.Errorf("请求 AI 服务失败: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("AI 服务返回错误: %d - %s", resp.StatusCode, string(body))
	}

	if err := json.NewDecoder(resp.Body).Decode(respBody); err != nil {
		return fmt.Errorf("解析响应失败: %w", err)
	}

	return nil
}

// Translate 翻译文本
func (c *AIClient) Translate(ctx context.Context, req TranslateRequest) (*TranslateResponse, error) {
	if req.SourceLanguage == "" {
		req.SourceLanguage = "auto"
	}
	if req.TargetLanguage == "" {
		req.TargetLanguage = ""
	}
	if req.Model == "" {
		req.Model = c.model
	}

	var resp TranslateResponse
	if err := c.doRequest(ctx, aiAPIPrefix+"/translate", req, &resp); err != nil {
		return nil, err
	}
	return &resp, nil
}

// TranslateArticle 翻译文章的标题、摘要与正文。
// 返回值 (titleOK, summaryOK, contentOK, err)：
// 标题翻译失败会直接返回错误（标题是文章的唯一标识，译坏了不该入库）；
// 摘要与正文翻译失败只记录不中断 —— 正文可能很长，偶发失败不该丢掉整篇。
func (c *AIClient) TranslateArticle(ctx context.Context, article *models.Article) (bool, bool, bool, error) {
	titleOK, summaryOK, contentOK := false, false, false

	if article.Title != "" {
		resp, err := c.Translate(ctx, TranslateRequest{
			Content: article.Title,
			Model:   c.model,
		})
		if err != nil {
			logx.Errorf("翻译标题失败: %v", err)
			return titleOK, summaryOK, contentOK, err
		}
		if resp.Success {
			// 直接使用翻译结果存储到 Title 字段
			article.Title = resp.TranslatedText
			titleOK = true
		}
	}

	if article.Summary != "" {
		resp, err := c.Translate(ctx, TranslateRequest{
			Content: article.Summary,
			Model:   c.model,
		})
		if err != nil {
			logx.Errorf("翻译摘要失败: %v", err)
		} else if resp.Success {
			// 直接使用翻译结果存储到 Summary 字段
			article.Summary = resp.TranslatedText
			summaryOK = true
		}
	}

	if article.Content != "" {
		resp, err := c.Translate(ctx, TranslateRequest{
			Content: article.Content,
			Model:   c.model,
		})
		if err != nil {
			logx.Errorf("翻译内容失败: %v", err)
		} else if resp.Success {
			// 直接使用翻译结果存储到 Content 字段
			article.Content = resp.TranslatedText
			contentOK = true
		}
	}

	return titleOK, summaryOK, contentOK, nil
}

// AnalyzeArticle 分析文章
//
// 调用 AI 模块的统一契约接口 /api/enrich：请求体 {title, content}，
// 响应是信封 {code, message, data}。
// ⚠ 业务错误时 HTTP 状态码仍是 200，错误码在信封的 code 字段里，
// 所以必须先判 code 再取 data，否则会把 data: null 当成正常结果。
//
// professions 是可选的职业清单（从 professions 表查的），传进去之后模型会
// 顺带输出「本文影响哪些职业、各自相关度」—— 「与你岗位相关度」的数据基础。
//
// tools 是可选的候选工具清单（从 tools 表查的在线工具），传进去之后模型会
// 顺带输出「本文相关的工具 slug」related_tool_slugs（0–3 个）—— 写 article_tool_relation 的依据。
func (c *AIClient) AnalyzeArticle(ctx context.Context, title, content string, professions []string, tools []AIToolRef) (*AIArticleResponse, error) {
	if title == "" && content == "" {
		return nil, fmt.Errorf("标题和内容不能同时为空")
	}

	// 截取内容前2000字符进行分析
	analyzeContent := content
	if len([]rune(analyzeContent)) > 2000 {
		runes := []rune(analyzeContent)
		analyzeContent = string(runes[:2000])
	}

	// /api/enrich 认 title、content 与可选的 professions / tools，不传 model
	req := AIArticleRequest{
		Title:       title,
		Content:     analyzeContent,
		Professions: professions,
		Tools:       tools,
	}

	var envelope AIEnrichEnvelope
	if err := c.doRequest(ctx, aiAPIPrefix+"/enrich", req, &envelope); err != nil {
		// HTTP 层错误（状态码非 200、网络失败、响应不是合法 JSON）
		return nil, fmt.Errorf("调用 AI 增强接口失败: %w", err)
	}

	// 业务错误：HTTP 200 但信封里的 code 非 200
	if envelope.Code != 200 {
		return nil, fmt.Errorf("AI 服务业务错误: code=%d, message=%s", envelope.Code, envelope.Message)
	}

	if envelope.Data == nil {
		return nil, fmt.Errorf("AI 服务返回空数据: code=%d, message=%s", envelope.Code, envelope.Message)
	}

	return envelope.Data, nil
}

// AnalyzeArticleAndSkip 如果文章非AI相关则返回true（应跳过）
func (c *AIClient) AnalyzeArticleAndSkip(ctx context.Context, title, content string, professions []string, tools []AIToolRef) (*AIArticleResponse, bool, error) {
	result, err := c.AnalyzeArticle(ctx, title, content, professions, tools)
	if err != nil {
		logx.Errorf("AI文章分析失败: %v", err)
		return nil, false, err // 分析失败时不跳过
	}

	if !result.IsAIRelated {
		logx.Infof("文章非AI相关内容，跳过处理 | 标题: %s | 原因: %s", title, result.Reason)
		return result, true, nil
	}

	logx.Infof("AI分析完成 | 标题: %s | 分类: %s | 置信度: %.2f | 摘要: %s",
		title, result.Category, result.Confidence, result.Summary)

	return result, false, nil
}

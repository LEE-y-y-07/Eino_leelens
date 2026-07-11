package adkagents

import (
	"context"
	"net/http"
	"sort"
	"time"

	"github.com/cloudwego/eino-ext/components/model/claude"
	"github.com/cloudwego/eino-ext/components/model/openai"
	einoModel "github.com/cloudwego/eino/components/model"
	"gitee.com/li-yuyanglee/leelens-backend/config"
	"gitee.com/li-yuyanglee/leelens-backend/internal/model"
	"gitee.com/li-yuyanglee/leelens-backend/internal/repository"
	"k8s.io/klog/v2"
)

// EnhancedModelProviderImpl 增强的模型提供者实现
type EnhancedModelProviderImpl struct {
	config           *config.Config
	apiKeyRepo       repository.APIKeyRepository
	apiKeyService    APIKeyService
	taskUsageService TaskUsageService
}

// NewEnhancedModelProvider 创建增强的模型提供者
func NewEnhancedModelProvider(
	cfg *config.Config,
	apiKeyRepo repository.APIKeyRepository,
	apiKeyService APIKeyService,
	taskUsageService TaskUsageService,
) (*EnhancedModelProviderImpl, error) {
	provider := &EnhancedModelProviderImpl{
		config:           cfg,
		apiKeyRepo:       apiKeyRepo,
		apiKeyService:    apiKeyService,
		taskUsageService: taskUsageService,
	}

	return provider, nil
}

// GetModel 获取指定名称的模型
func (p *EnhancedModelProviderImpl) GetModel(name string) (einoModel.BaseChatModel, error) {
	klog.V(6).Infof("EnhancedModelProvider.GetModel: name=%s", name)

	// 如果 name 为空，尝试使用数据库中的最高优先级模型
	if name == "" {
		apiKey, err := p.apiKeyRepo.GetHighestPriority(context.Background())
		if err == nil && apiKey != nil {
			klog.V(6).Infof("EnhancedModelProvider.GetModel: found highest priority model in DB: %s", apiKey.Name)
			// 使用查到的名称递归调用
			return p.GetModel(apiKey.Name)
		}
		// 数据库无可用模型，返回错误
		klog.Errorf("EnhancedModelProvider.GetModel: no available model in database")
		return nil, ErrNoAvailableModel
	}

	// 从数据库获取 API Key 配置
	apiKey, err := p.apiKeyRepo.GetByName(context.Background(), name)
	if err != nil {
		klog.Warningf("EnhancedModelProvider.GetModel: failed to get API Key %s: %v", name, err)
		return nil, ErrAPIKeyNotFound
	}

	// 检查是否可用
	if !apiKey.IsAvailable() {
		klog.Warningf("EnhancedModelProvider.GetModel: API Key %s is not available (status=%s, rate_limit_reset_at=%v)",
			name, apiKey.Status, apiKey.RateLimitResetAt)
		return nil, ErrModelUnavailable
	}

	// 创建 ChatModel 实例
	chatModel, err := p.createChatModel(apiKey)
	if err != nil {
		klog.Errorf("EnhancedModelProvider.GetModel: failed to create ChatModel for %s: %v", name, err)
		return nil, err
	}

	klog.V(6).Infof("EnhancedModelProvider.GetModel: created model %s", name)
	return chatModel.ChatModel, nil
}

// DefaultModel 获取默认模型
// 不再提供默认模型，直接从数据库获取最高优先级的模型
func (p *EnhancedModelProviderImpl) DefaultModel() einoModel.BaseChatModel {
	apiKey, err := p.apiKeyRepo.GetHighestPriority(context.Background())
	if err != nil || apiKey == nil {
		klog.Errorf("EnhancedModelProvider.DefaultModel: no available model in database")
		return nil
	}
	chatModel, err := p.GetModel(apiKey.Name)
	if err != nil {
		klog.Errorf("EnhancedModelProvider.DefaultModel: failed to get model %s: %v", apiKey.Name, err)
		return nil
	}
	return chatModel
}

// GetModelPool 获取模型池（按优先级排序）
func (p *EnhancedModelProviderImpl) GetModelPool(ctx context.Context, names []string) ([]*ModelWithMetadata, error) {
	klog.V(6).Infof("EnhancedModelProvider.GetModelPool: getting models for names %v", names)

	// 从数据库获取 API Key 配置列表
	var apiKeys []*model.APIKey
	var err error
	if len(names) == 0 {
		// 如果未指定名称，获取所有配置
		apiKeys, err = p.apiKeyRepo.List(ctx)
	} else {
		apiKeys, err = p.apiKeyRepo.ListByNames(ctx, names)
	}
	if err != nil {
		klog.Errorf("EnhancedModelProvider.GetModelPool: failed to get API Keys: %v", err)
		return nil, err
	}

	// 显式按优先级排序（priority 升序、id 升序 —— 数字越小优先级越高，与 GetHighestPriority 一致）。
	// ProxyChatModel 始终取 availableModels[0]，此排序保证选到最高优先级模型，
	// 不再依赖底层仓储的返回顺序（修复"注释称按优先级排序但实际未排序"的问题）。
	sort.SliceStable(apiKeys, func(i, j int) bool {
		if apiKeys[i].Priority != apiKeys[j].Priority {
			return apiKeys[i].Priority < apiKeys[j].Priority
		}
		return apiKeys[i].ID < apiKeys[j].ID
	})

	// 过滤可用的配置并创建模型
	models := make([]*ModelWithMetadata, 0, len(apiKeys))
	for _, apiKey := range apiKeys {
		if !apiKey.IsAvailable() {
			klog.V(6).Infof("EnhancedModelProvider.GetModelPool: skipping unavailable model %s", apiKey.Name)
			continue
		}

		// 创建 ChatModel 实例
		chatModel, err := p.createChatModel(apiKey)
		if err != nil {
			klog.Errorf("EnhancedModelProvider.GetModelPool: failed to create ChatModel for %s: %v", apiKey.Name, err)
			continue
		}

		models = append(models, chatModel)
	}

	klog.V(6).Infof("EnhancedModelProvider.GetModelPool: got %d available models", len(models))
	return models, nil
}

// createChatModel 创建 ChatModel 实例
func (p *EnhancedModelProviderImpl) createChatModel(apiKey *model.APIKey) (*ModelWithMetadata, error) {
	// 根据 provider 类型创建不同的 ChatModel
	// anthropic 使用 Claude 原生格式（支持 thinking 等特性）
	switch apiKey.Provider {
	case "anthropic":
		return p.createClaudeChatModel(apiKey)
	default:
		return p.createOpenAIChatModel(apiKey)
	}
}

// createOpenAIChatModel 创建 OpenAI 兼容的 ChatModel
func (p *EnhancedModelProviderImpl) createOpenAIChatModel(apiKey *model.APIKey) (*ModelWithMetadata, error) {
	// 复用 robust transport ——
	// 没这个的话,OpenAI 兼容 client 默认 transport 没任何超时,网关半挂死/响应头不到来时整个调用会卡死。
	// 我们之前 GLM/DeepSeek 卡住的根因就在这。统一加上分项超时。
	httpClient := &http.Client{Transport: newRobustTransport()}
	openaiConfig := &openai.ChatModelConfig{
		BaseURL:    apiKey.BaseURL,
		APIKey:     apiKey.APIKey,
		Model:      apiKey.Model,
		HTTPClient: httpClient,
	}

	chatModel, err := openai.NewChatModel(context.Background(), openaiConfig)
	if err != nil {
		return nil, err
	}

	return &ModelWithMetadata{
		ChatModel:  chatModel,
		APIKeyName: apiKey.Name,
		APIKeyID:   apiKey.ID,
		LLMModel:   apiKey.Model,
	}, nil
}

// createClaudeChatModel 创建 Claude 原生格式的 ChatModel
func (p *EnhancedModelProviderImpl) createClaudeChatModel(apiKey *model.APIKey) (*ModelWithMetadata, error) {
	baseURL := apiKey.BaseURL
	claudeConfig := &claude.Config{
		APIKey:     apiKey.APIKey,
		Model:      apiKey.Model,
		BaseURL:    &baseURL,
		MaxTokens:  4096,
		HTTPClient: NewClaudeHTTPClient(), // 使用 Claude Code 伪装 HTTP Client
	}

	chatModel, err := claude.NewChatModel(context.Background(), claudeConfig)
	if err != nil {
		return nil, err
	}

	return &ModelWithMetadata{
		ChatModel:  chatModel,
		APIKeyName: apiKey.Name,
		APIKeyID:   apiKey.ID,
		LLMModel:   apiKey.Model,
	}, nil
}

// MarkModelUnavailable 标记模型为不可用
func (p *EnhancedModelProviderImpl) MarkModelUnavailable(ctx context.Context, modelName string, resetTime time.Time) error {
	// 获取 API Key 配置
	apiKey, err := p.apiKeyRepo.GetByName(ctx, modelName)
	if err != nil {
		return err
	}

	// 标记为不可用
	err = p.apiKeyService.MarkUnavailable(ctx, apiKey.ID, resetTime)
	if err != nil {
		return err
	}

	klog.Warningf("EnhancedModelProvider.MarkModelUnavailable: marked model %s as unavailable, reset at %v", modelName, resetTime)
	return nil
}

// GetRateLimitResetAt 查询某个 key 当前的 rate-limit 解冻时间
// 用于在所有 key 都被标 rate-limit-unavailable 时，决定等待到何时再重试
func (p *EnhancedModelProviderImpl) GetRateLimitResetAt(ctx context.Context, modelName string) (time.Time, bool) {
	apiKey, err := p.apiKeyRepo.GetByName(ctx, modelName)
	if err != nil || apiKey == nil || apiKey.RateLimitResetAt == nil {
		return time.Time{}, false
	}
	return *apiKey.RateLimitResetAt, true
}

// GetNextModel 获取下一个可用模型
func (p *EnhancedModelProviderImpl) GetNextModel(ctx context.Context, currentModelName string, poolNames []string) (*ModelWithMetadata, error) {
	// 获取模型池
	models, err := p.GetModelPool(ctx, poolNames)
	if err != nil {
		return nil, err
	}

	if len(models) == 0 {
		return nil, ErrNoAvailableModel
	}

	// 找到当前模型的位置
	currentIndex := -1
	for i, model := range models {
		if model.APIKeyName == currentModelName {
			currentIndex = i
			break
		}
	}

	// 如果当前模型不在池中，返回第一个可用模型
	if currentIndex == -1 {
		klog.V(6).Infof("EnhancedModelProvider.GetNextModel: current model not in pool, returning first model")
		return models[0], nil
	}

	// 返回下一个模型
	if currentIndex+1 < len(models) {
		nextModel := models[currentIndex+1]
		klog.V(6).Infof("EnhancedModelProvider.GetNextModel: switching from index %d to %d", currentIndex, currentIndex+1)
		return nextModel, nil
	}

	// 没有下一个模型
	return nil, ErrNoAvailableModel
}

package config

const (
	EnvProduction = "production"
	EnvDebug      = "debug"
	EnvTest       = "test"
)

type TokenConfig struct {
	Address         string `mapstructure:"address"`
	Decimals        uint8  `mapstructure:"decimals"`
	CreditsPerToken uint64 `mapstructure:"credits_per_token"`
}

type BlockchainNetworkConfig struct {
	ChainID            uint64                 `mapstructure:"chain_id"`
	RpcEndpoint        string                 `mapstructure:"rpc_endpoint"`
	RPS                uint64                 `mapstructure:"rps"`
	StartBlockNum      uint64                 `mapstructure:"start_block_num"`
	LogBlockRange      uint64                 `mapstructure:"log_block_range"`
	ScanInterval       uint64                 `mapstructure:"scan_interval"`
	ConfirmationBlocks uint64                 `mapstructure:"confirmation_blocks"`
	ReceivingAddress   string                 `mapstructure:"receiving_address"`
	Tokens             map[string]TokenConfig `mapstructure:"tokens"`
}

type PurchaseBonusTierConfig struct {
	MinPurchases uint64 `mapstructure:"min_purchases"`
	ExtraRatio   string `mapstructure:"extra_ratio"`
}

type AppConfig struct {
	Environment string `mapstructure:"environment"`

	Db struct {
		Driver           string `mapstructure:"driver"`
		ConnectionString string `mapstructure:"connection"`
		Log              struct {
			Level       string `mapstructure:"level"`
			Output      string `mapstructure:"output"`
			MaxFileSize int    `mapstructure:"max_file_size"`
			MaxDays     int    `mapstructure:"max_days"`
			MaxFileNum  int    `mapstructure:"max_file_num"`
		} `mapstructure:"log"`
	} `mapstructure:"db"`

	Log struct {
		Level       string `mapstructure:"level"`
		Output      string `mapstructure:"output"`
		MaxFileSize int    `mapstructure:"max_file_size"`
		MaxDays     int    `mapstructure:"max_days"`
		MaxFileNum  int    `mapstructure:"max_file_num"`
	} `mapstructure:"log"`

	Http struct {
		Host         string `mapstructure:"host"`
		Port         string `mapstructure:"port"`
		MaxBodyBytes int64  `mapstructure:"max_body_bytes"`
		PublicOrigin string `mapstructure:"public_origin"`

		JWT struct {
			SecretKey     string `mapstructure:"secret_key"`
			SecretKeyFile string `mapstructure:"secret_key_file"`
			ExpiresIn     uint64 `mapstructure:"expires_in"`
		} `mapstructure:"jwt"`

		Turnstile struct {
			SecretKey string `mapstructure:"secret_key"`
		} `mapstructure:"turnstile"`
	} `mapstructure:"http"`

	Blockchains map[string]BlockchainNetworkConfig `mapstructure:"blockchains"`

	Bridge struct {
		BaseURL    string `mapstructure:"base_url"`
		APIKey     string `mapstructure:"api_key"`
		APIKeyFile string `mapstructure:"api_key_file"`
	} `mapstructure:"bridge"`

	Relay struct {
		BaseURL string `mapstructure:"base_url"`
	} `mapstructure:"relay"`

	HuggingFace struct {
		APIBaseURL      string  `mapstructure:"api_base_url"`
		TimeoutSeconds  float64 `mapstructure:"timeout_seconds"`
		CacheTTLSeconds float64 `mapstructure:"cache_ttl_seconds"`
	} `mapstructure:"huggingface"`

	LLM struct {
		DefaultMaxTokens              uint64            `mapstructure:"default_max_tokens"`
		DefaultVramLimit              uint64            `mapstructure:"default_vram_limit"`
		LoadedModelsRefreshInterval   uint64            `mapstructure:"loaded_models_refresh_interval"`
		ModelsCatalogRefreshInterval  uint64            `mapstructure:"models_catalog_refresh_interval"`
		QueuedPriorityRefreshInterval uint64            `mapstructure:"queued_priority_refresh_interval"`
		ExecutionTimeCacheTTL         uint64            `mapstructure:"execution_time_cache_ttl"`
		MinCatalogOnDiskNodeCount     uint64            `mapstructure:"min_catalog_on_disk_node_count"`
		BaseVRAM                      uint64            `mapstructure:"base_vram"`
		EmptyQueueMedianPriorityGwei  string            `mapstructure:"empty_queue_median_priority_gwei"`
		MinPriorityGwei               string            `mapstructure:"min_priority_gwei"`
		MaxPriorityGwei               string            `mapstructure:"max_priority_gwei"`
		CreditsPerGwei                string            `mapstructure:"credits_per_gwei"`
		DefaultAutoMaxCreditsPerTask  string            `mapstructure:"default_auto_max_credits_per_task"`
		MaxTaskPriceCNX               map[string]string `mapstructure:"max_task_price_cnx"`
		MinTaskPriceCNX               map[string]string `mapstructure:"min_task_price_cnx"`
		JobSubmitTimeout              uint64            `mapstructure:"job_submit_timeout"`
		JobRetentionDays              uint64            `mapstructure:"job_retention_days"`
		TaskResultDir                 string            `mapstructure:"task_result_dir"`
		ProjectRecentRequestsLimit    uint64            `mapstructure:"project_recent_requests_limit"`
		MaxCrynuxTaskArgsBytes        uint64            `mapstructure:"max_crynux_task_args_bytes"`
	} `mapstructure:"llm"`

	UsageStats struct {
		RecentFailureWindowSeconds uint64 `mapstructure:"recent_failure_window_seconds"`
		RecentFailureRateThreshold string `mapstructure:"recent_failure_rate_threshold"`
	} `mapstructure:"usage_stats"`

	Credits struct {
		SignupBonus uint64 `mapstructure:"signup_bonus"`
		Referral    struct {
			DepositRewardRatio string                    `mapstructure:"deposit_reward_ratio"`
			InviteeBonus       uint64                    `mapstructure:"invitee_bonus"`
			PurchaseBonusTiers []PurchaseBonusTierConfig `mapstructure:"purchase_bonus_tiers"`
		} `mapstructure:"referral"`
	} `mapstructure:"credits"`

	TaskVersions struct {
		LLM   string `mapstructure:"llm"`
		Image string `mapstructure:"image"`
		Video string `mapstructure:"video"`
	} `mapstructure:"task_versions"`

	TaskSchema struct {
		StableDiffusionInference    string `mapstructure:"stable_diffusion_inference"`
		GPTInference                string `mapstructure:"gpt_inference"`
		StableDiffusionFinetuneLora string `mapstructure:"stable_diffusion_finetune_lora"`
		VideoInference              string `mapstructure:"video_inference"`
	} `mapstructure:"task_schema"`

	ModelCapabilitiesFile string                     `mapstructure:"model_capabilities_file"`
	ModelCapabilities     map[string]ModelCapability `mapstructure:"-"`

	TaskArgsRules TaskArgsRulesConfig `mapstructure:"task_args_rules"`

	Provider ProviderConfig `mapstructure:"provider"`
}

// TaskArgsRulesConfig holds configurable Image TaskArgs field × model forbid lists.
// Layer-1 rules (for example strength without images) are fixed in code, not here.
type TaskArgsRulesConfig struct {
	FieldForbiddenModels map[string][]string `mapstructure:"field_forbidden_models"`
}

type ProviderUsageWeightsConfig struct {
	InputTokens           string `mapstructure:"input_tokens" json:"input_tokens,omitempty"`
	OutputTokens          string `mapstructure:"output_tokens" json:"output_tokens,omitempty"`
	CachedInputTokens     string `mapstructure:"cached_input_tokens" json:"cached_input_tokens,omitempty"`
	CacheWriteInputTokens string `mapstructure:"cache_write_input_tokens" json:"cache_write_input_tokens,omitempty"`
	ReasoningTokens       string `mapstructure:"reasoning_tokens" json:"reasoning_tokens,omitempty"`
	ToolUsePromptTokens   string `mapstructure:"tool_use_prompt_tokens" json:"tool_use_prompt_tokens,omitempty"`
	ImageInputTokens      string `mapstructure:"image_input_tokens" json:"image_input_tokens,omitempty"`
	ImageOutputTokens     string `mapstructure:"image_output_tokens" json:"image_output_tokens,omitempty"`
}

// Provider API kinds select which public endpoints a configured model may serve.
const (
	ProviderAPIKindChat  = "chat"
	ProviderAPIKindImage = "image"
)

type ProviderModelConfig struct {
	Name         string                     `mapstructure:"name" json:"name"`
	APIKind      string                     `mapstructure:"api_kind" json:"api_kind"`
	UsageWeights ProviderUsageWeightsConfig `mapstructure:"usage_weights" json:"usage_weights"`
}

type ProviderServiceConfig struct {
	DisplayName                        string                `mapstructure:"display_name" json:"display_name"`
	BaseURL                            string                `mapstructure:"base_url" json:"base_url"`
	ConnectTimeoutSeconds              uint64                `mapstructure:"connect_timeout_seconds" json:"connect_timeout_seconds"`
	ResponseHeaderTimeoutSeconds       uint64                `mapstructure:"response_header_timeout_seconds" json:"response_header_timeout_seconds"`
	StreamIdleTimeoutSeconds           uint64                `mapstructure:"stream_idle_timeout_seconds" json:"stream_idle_timeout_seconds"`
	RequestTimeoutSeconds              uint64                `mapstructure:"request_timeout_seconds" json:"request_timeout_seconds"`
	CredentialValidationTimeoutSeconds uint64                `mapstructure:"credential_validation_timeout_seconds" json:"credential_validation_timeout_seconds"`
	Models                             []ProviderModelConfig `mapstructure:"models" json:"models"`
}

type ProviderWalletNetworkConfig struct {
	DisplayName            string `mapstructure:"display_name"`
	BenefitAddressContract string `mapstructure:"benefit_address_contract"`
	FixedWithdrawalFeeCNX  string `mapstructure:"fixed_withdrawal_fee_cnx"`
	WithdrawalMinCNX       string `mapstructure:"withdrawal_min_cnx"`
	MaxWithdrawalsPerDay   uint64 `mapstructure:"max_withdrawals_per_day"`
	FeeReceiverAddress     string `mapstructure:"fee_receiver_address"`
}

type ProviderWalletConfig struct {
	SignerAddress string                                 `mapstructure:"signer_address"`
	Networks      map[string]ProviderWalletNetworkConfig `mapstructure:"networks"`
}

type ProviderKeyEncryptionConfig struct {
	EncryptionKeyFile string `mapstructure:"encryption_key_file"`
}

type ProviderConfig struct {
	MaxConcurrencyPerKey          uint64                           `mapstructure:"max_concurrency_per_key"`
	SchedulerIntervalMilliseconds uint64                           `mapstructure:"scheduler_interval_milliseconds"`
	SchedulerBatchSize            uint64                           `mapstructure:"scheduler_batch_size"`
	DefaultQueueTimeoutSeconds    uint64                           `mapstructure:"default_queue_timeout_seconds"`
	DefaultMaxInputTokens         uint64                           `mapstructure:"default_max_input_tokens"`
	DefaultMaxOutputTokens        uint64                           `mapstructure:"default_max_output_tokens"`
	MaxAttemptsPerJob             uint64                           `mapstructure:"max_attempts_per_job"`
	KeySuspensionThreshold        int                              `mapstructure:"key_suspension_threshold"`
	KeyCooldownSeconds            uint64                           `mapstructure:"key_cooldown_seconds"`
	StreamSubscriberBuffer        uint64                           `mapstructure:"stream_subscriber_buffer"`
	ShutdownTimeoutSeconds        uint64                           `mapstructure:"shutdown_timeout_seconds"`
	MaxSecretBytes                uint64                           `mapstructure:"max_secret_bytes"`
	MaxInputImageBytes            uint64                           `mapstructure:"max_input_image_bytes"`
	KeyEncryption                 ProviderKeyEncryptionConfig      `mapstructure:"key_encryption"`
	ServicesFile                  string                           `mapstructure:"services_file"`
	Services                      map[string]ProviderServiceConfig `mapstructure:"-"`
	Wallet                        ProviderWalletConfig             `mapstructure:"wallet"`
}

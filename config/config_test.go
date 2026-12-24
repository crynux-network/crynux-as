package config

import (
	"math/big"
	"strings"
	"testing"

	"github.com/spf13/viper"
)

func TestCheckTaskArgsRulesConfigRequiresFieldForbiddenModels(t *testing.T) {
	v := viper.New()
	prev := GetConfig()
	t.Cleanup(func() { SetConfigForTest(prev) })

	SetConfigForTest(&AppConfig{})
	err := checkTaskArgsRulesConfig(v)
	if err == nil {
		t.Fatal("missing field_forbidden_models was accepted")
	}
	if !strings.Contains(err.Error(), "task_args_rules.field_forbidden_models is not set") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestCheckTaskArgsRulesConfigRejectsUnknownField(t *testing.T) {
	v := viper.New()
	v.Set("task_args_rules.field_forbidden_models", map[string][]string{
		"guidance_scale": {"org/model"},
	})
	prev := GetConfig()
	t.Cleanup(func() { SetConfigForTest(prev) })

	cfg := &AppConfig{}
	cfg.TaskArgsRules.FieldForbiddenModels = map[string][]string{
		"guidance_scale": {"org/model"},
	}
	SetConfigForTest(cfg)
	err := checkTaskArgsRulesConfig(v)
	if err == nil {
		t.Fatal("unknown field key was accepted")
	}
	if !strings.Contains(err.Error(), "unknown field") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestCheckTaskArgsRulesConfigAllowsEmptyMap(t *testing.T) {
	v := viper.New()
	v.Set("task_args_rules.field_forbidden_models", map[string][]string{})
	prev := GetConfig()
	t.Cleanup(func() { SetConfigForTest(prev) })

	cfg := &AppConfig{}
	cfg.TaskArgsRules.FieldForbiddenModels = map[string][]string{}
	SetConfigForTest(cfg)
	if err := checkTaskArgsRulesConfig(v); err != nil {
		t.Fatal(err)
	}
}

func TestCheckLLMConfigRejectsZeroModelsCatalogRefreshInterval(t *testing.T) {
	prev := GetConfig()
	t.Cleanup(func() { SetConfigForTest(prev) })

	cfg := &AppConfig{}
	cfg.LLM.DefaultMaxTokens = 1
	cfg.LLM.DefaultVramLimit = 1
	cfg.LLM.LoadedModelsRefreshInterval = 1
	cfg.LLM.ModelsCatalogRefreshInterval = 0
	SetConfigForTest(cfg)

	err := checkLLMConfig()
	if err == nil {
		t.Fatal("zero models_catalog_refresh_interval was accepted")
	}
	if !strings.Contains(err.Error(), "models_catalog_refresh_interval") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestCheckProviderRequiredUsageWeightsImage(t *testing.T) {
	err := checkProviderRequiredUsageWeights("openai", "gpt-image-2", ProviderAPIKindImage, ProviderUsageWeightsConfig{
		InputTokens: "1",
	})
	if err == nil {
		t.Fatal("image model missing image token weights was accepted")
	}
	err = checkProviderRequiredUsageWeights("openai", "gpt-image-2", ProviderAPIKindImage, ProviderUsageWeightsConfig{
		InputTokens:       "0.625",
		ImageInputTokens:  "1",
		ImageOutputTokens: "3.75",
	})
	if err != nil {
		t.Fatal(err)
	}
	err = checkProviderRequiredUsageWeights("google", "gemini-3.1-flash-image", ProviderAPIKindImage, ProviderUsageWeightsConfig{
		InputTokens:       "1",
		ImageInputTokens:  "1",
		ImageOutputTokens: "120",
	})
	if err == nil {
		t.Fatal("google image model missing reasoning_tokens was accepted")
	}
	err = checkProviderRequiredUsageWeights("google", "gemini-3.1-flash-image", ProviderAPIKindImage, ProviderUsageWeightsConfig{
		InputTokens:       "1",
		ImageInputTokens:  "1",
		ImageOutputTokens: "120",
		ReasoningTokens:   "6",
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestCheckProviderRequiredUsageWeightsChatDoesNotRequireImage(t *testing.T) {
	err := checkProviderRequiredUsageWeights("openai", "gpt-6-astra", ProviderAPIKindChat, ProviderUsageWeightsConfig{
		InputTokens:     "1",
		OutputTokens:    "5",
		ReasoningTokens: "5",
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestParseEmptyQueueMedianPriorityGweiPreservesLargeInteger(t *testing.T) {
	cfg := &AppConfig{}
	cfg.LLM.EmptyQueueMedianPriorityGwei = "20000000000"

	got, err := cfg.ParseEmptyQueueMedianPriorityGwei()
	if err != nil {
		t.Fatal(err)
	}
	if got.String() != "20000000000" {
		t.Fatalf("median priority = %s, want 20000000000", got)
	}
}

func TestParseEmptyQueueMedianPriorityGweiRejectsInvalidValues(t *testing.T) {
	for _, value := range []string{"", "0", "-1", "+1", "1.5", " 1"} {
		cfg := &AppConfig{}
		cfg.LLM.EmptyQueueMedianPriorityGwei = value
		if _, err := cfg.ParseEmptyQueueMedianPriorityGwei(); err == nil {
			t.Errorf("median priority %q was accepted", value)
		}
	}
}

func TestMaxTaskFeeGwei(t *testing.T) {
	cfg := &AppConfig{}
	cfg.LLM.MaxTaskPriceCNX = map[string]string{
		MaxTaskPriceProviderCrynux: "0.001",
		"openai":                   "0.002",
	}
	got, err := cfg.MaxTaskFeeGwei(MaxTaskPriceProviderCrynux)
	if err != nil {
		t.Fatal(err)
	}
	want := big.NewInt(1_000_000)
	if got.Cmp(want) != 0 {
		t.Fatalf("MaxTaskFeeGwei(crynux) = %s, want %s", got.String(), want.String())
	}
	got, err = cfg.MaxTaskFeeGwei("openai")
	if err != nil {
		t.Fatal(err)
	}
	want = big.NewInt(2_000_000)
	if got.Cmp(want) != 0 {
		t.Fatalf("MaxTaskFeeGwei(openai) = %s, want %s", got.String(), want.String())
	}
}

func TestMaxTaskFeeGweiRejectsInvalidValues(t *testing.T) {
	for _, value := range []string{"", "0", "-1", "abc", "1e-12"} {
		cfg := &AppConfig{}
		cfg.LLM.MaxTaskPriceCNX = map[string]string{
			MaxTaskPriceProviderCrynux: value,
		}
		if _, err := cfg.MaxTaskFeeGwei(MaxTaskPriceProviderCrynux); err == nil {
			t.Errorf("max_task_price_cnx %q was accepted", value)
		}
	}
	cfg := &AppConfig{}
	cfg.LLM.MaxTaskPriceCNX = map[string]string{
		MaxTaskPriceProviderCrynux: "0.001",
	}
	if _, err := cfg.MaxTaskFeeGwei("openai"); err == nil {
		t.Fatal("missing provider max_task_price_cnx was accepted")
	}
}

func TestMinTaskFeeGweiAllowsZero(t *testing.T) {
	cfg := &AppConfig{}
	cfg.LLM.MinTaskPriceCNX = map[string]string{
		MaxTaskPriceProviderCrynux: "0",
		MinTaskPriceProviders:      "0.001",
	}
	got, err := cfg.MinTaskFeeGwei(MaxTaskPriceProviderCrynux)
	if err != nil {
		t.Fatal(err)
	}
	if got.Sign() != 0 {
		t.Fatalf("MinTaskFeeGwei(crynux) = %s, want 0", got.String())
	}
	got, err = cfg.MinTaskFeeGwei(MinTaskPriceProviders)
	if err != nil {
		t.Fatal(err)
	}
	want := big.NewInt(1_000_000)
	if got.Cmp(want) != 0 {
		t.Fatalf("MinTaskFeeGwei(providers) = %s, want %s", got.String(), want.String())
	}
}

func TestMinTaskFeeGweiRejectsInvalidValues(t *testing.T) {
	for _, value := range []string{"", "-1", "abc"} {
		cfg := &AppConfig{}
		cfg.LLM.MinTaskPriceCNX = map[string]string{
			MaxTaskPriceProviderCrynux: value,
			MinTaskPriceProviders:      "0",
		}
		if _, err := cfg.MinTaskFeeGwei(MaxTaskPriceProviderCrynux); err == nil {
			t.Errorf("min_task_price_cnx %q was accepted", value)
		}
	}
	cfg := &AppConfig{}
	cfg.LLM.MinTaskPriceCNX = map[string]string{
		MaxTaskPriceProviderCrynux: "0",
	}
	if _, err := cfg.MinTaskFeeGwei(MinTaskPriceProviders); err == nil {
		t.Fatal("missing providers min_task_price_cnx was accepted")
	}
	cfg.LLM.MinTaskPriceCNX = map[string]string{
		MaxTaskPriceProviderCrynux: "0",
		MinTaskPriceProviders:      "0",
	}
	if _, err := cfg.MinTaskFeeGwei("openai"); err == nil {
		t.Fatal("legacy openai min_task_price_cnx key was accepted")
	}
}

func TestCheckMinTaskPriceCNXConfigRejectsAboveMax(t *testing.T) {
	prev := GetConfig()
	t.Cleanup(func() { SetConfigForTest(prev) })
	cfg := &AppConfig{}
	cfg.LLM.MaxTaskPriceCNX = map[string]string{
		MaxTaskPriceProviderCrynux: "0.001",
		"openai":                   "0.001",
	}
	cfg.LLM.MinTaskPriceCNX = map[string]string{
		MaxTaskPriceProviderCrynux: "0.002",
		MinTaskPriceProviders:      "0",
	}
	SetConfigForTest(cfg)
	if err := checkMinTaskPriceCNXConfig(); err == nil {
		t.Fatal("crynux min above max was accepted")
	}

	cfg.LLM.MinTaskPriceCNX = map[string]string{
		MaxTaskPriceProviderCrynux: "0",
		MinTaskPriceProviders:      "0.002",
	}
	SetConfigForTest(cfg)
	if err := checkMinTaskPriceCNXConfig(); err == nil {
		t.Fatal("providers min above openai max was accepted")
	}
}

func TestCheckMinTaskPriceCNXConfigRejectsLegacyProviderKeys(t *testing.T) {
	prev := GetConfig()
	t.Cleanup(func() { SetConfigForTest(prev) })
	cfg := &AppConfig{}
	cfg.LLM.MaxTaskPriceCNX = map[string]string{
		MaxTaskPriceProviderCrynux: "0.001",
		"openai":                   "100",
	}
	cfg.LLM.MinTaskPriceCNX = map[string]string{
		MaxTaskPriceProviderCrynux: "0",
		"openai":                   "0.5",
	}
	SetConfigForTest(cfg)
	if err := checkMinTaskPriceCNXConfig(); err == nil {
		t.Fatal("legacy openai min_task_price_cnx key was accepted")
	}
}

func TestCheckMinTaskPriceCNXConfigAcceptsCrynuxAndProviders(t *testing.T) {
	prev := GetConfig()
	t.Cleanup(func() { SetConfigForTest(prev) })
	cfg := &AppConfig{}
	cfg.LLM.MaxTaskPriceCNX = map[string]string{
		MaxTaskPriceProviderCrynux: "0.001",
		"openai":                   "100",
		"anthropic":                "100",
	}
	cfg.LLM.MinTaskPriceCNX = map[string]string{
		MaxTaskPriceProviderCrynux: "0",
		MinTaskPriceProviders:      "0.5",
	}
	SetConfigForTest(cfg)
	if err := checkMinTaskPriceCNXConfig(); err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
}

func TestCheckHttpConfigRejectsEmptyJWTSecretOutsideTest(t *testing.T) {
	prev := GetConfig()
	t.Cleanup(func() { SetConfigForTest(prev) })

	cfg := &AppConfig{Environment: EnvDebug}
	cfg.Http.MaxBodyBytes = 1024
	cfg.Http.PublicOrigin = "https://api.example.com"
	cfg.Http.JWT.ExpiresIn = 3600
	cfg.Http.JWT.SecretKey = ""
	cfg.Http.Turnstile.SecretKey = "turnstile-secret"
	SetConfigForTest(cfg)
	if err := checkHttpConfig(); err == nil {
		t.Fatal("empty JWT secret was accepted outside test environment")
	}

	cfg.Http.JWT.SecretKey = "non-empty-secret"
	SetConfigForTest(cfg)
	if err := checkHttpConfig(); err != nil {
		t.Fatalf("non-empty JWT secret rejected: %v", err)
	}

	cfg.Environment = EnvTest
	cfg.Http.JWT.SecretKey = ""
	cfg.Http.Turnstile.SecretKey = ""
	SetConfigForTest(cfg)
	if err := checkHttpConfig(); err != nil {
		t.Fatalf("empty JWT secret rejected in test environment: %v", err)
	}
}

func TestCheckHttpConfigRejectsEmptyTurnstileSecretOutsideTest(t *testing.T) {
	prev := GetConfig()
	t.Cleanup(func() { SetConfigForTest(prev) })

	cfg := &AppConfig{Environment: EnvDebug}
	cfg.Http.MaxBodyBytes = 1024
	cfg.Http.PublicOrigin = "https://api.example.com"
	cfg.Http.JWT.ExpiresIn = 3600
	cfg.Http.JWT.SecretKey = "jwt-secret"
	cfg.Http.Turnstile.SecretKey = ""
	SetConfigForTest(cfg)
	if err := checkHttpConfig(); err == nil {
		t.Fatal("empty Turnstile secret was accepted outside test environment")
	}

	cfg.Http.Turnstile.SecretKey = "turnstile-secret"
	SetConfigForTest(cfg)
	if err := checkHttpConfig(); err != nil {
		t.Fatalf("non-empty Turnstile secret rejected: %v", err)
	}

	cfg.Environment = EnvTest
	cfg.Http.Turnstile.SecretKey = ""
	SetConfigForTest(cfg)
	if err := checkHttpConfig(); err != nil {
		t.Fatalf("empty Turnstile secret rejected in test environment: %v", err)
	}
}

func TestNormalizePublicOrigin(t *testing.T) {
	got, err := normalizePublicOrigin(" https://api.example.com/ ")
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if got != "https://api.example.com" {
		t.Fatalf("got %q", got)
	}
	if _, err := normalizePublicOrigin(""); err == nil {
		t.Fatal("empty origin accepted")
	}
	if _, err := normalizePublicOrigin("https://api.example.com/v1"); err == nil {
		t.Fatal("path accepted")
	}
	if _, err := normalizePublicOrigin("ftp://api.example.com"); err == nil {
		t.Fatal("ftp scheme accepted")
	}
}

func TestProviderSuspensionThreshold(t *testing.T) {
	for _, value := range []string{"null", "0", "-1", "1.5", "true", "1", "3"} {
		v := viper.New()
		v.SetConfigType("yaml")
		if err := v.ReadConfig(strings.NewReader("provider: {key_suspension_threshold: " + value + "}")); err != nil {
			t.Fatal(err)
		}
		valid := value == "1" || value == "3"
		if err := checkKeySuspensionThreshold(v); (err == nil) != valid {
			t.Fatalf("threshold %s: %v", value, err)
		}
	}
}

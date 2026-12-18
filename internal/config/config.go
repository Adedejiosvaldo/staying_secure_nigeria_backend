package config

import (
	"fmt"
	"os"
	"strconv"
	"time"

	"github.com/joho/godotenv"
)

// Config is the server configuration for SafeTrace Version 1 (Trip Mode).
// Values come from the environment, or a local .env file that is never
// committed (see .env.example).
type Config struct {
	Port        string
	DatabaseURL string

	// InviteCode, when set, is required to register a phone. Use it to keep
	// the January test closed.
	InviteCode string

	// SMS
	SMSProvider      string // log | twilio | termii
	SMSFrom          string // sender ID or number
	TwilioAccountSID string
	TwilioAuthToken  string
	SMSFallback      string
	SMSGateURL       string
	SMSGateUser      string
	SMSGatePassword  string
	TermiiAPIKey     string
	TermiiChannel    string
	TermiiBaseURL    string

	// Trip Mode
	CorridorsFile    string        // optional JSON file replacing the built-in corridor list
	WatchdogInterval time.Duration // how often silent trips are checked

	// Legacy fields used only by the pre-Version 1 packages (internal/services,
	// internal/handlers). The Version 1 server does not read them.
	RedisURL                 string
	HMACSecret               string
	JWTSecret                string
	TwilioPhoneNumber        string
	FCMCredentialsPath       string
	MapboxToken              string
	HeartbeatIntervalSeconds int
	HeartbeatWindowSeconds   int
	LastGaspTimeoutSeconds   int
	SilentPromptSeconds      int
	BlackboxRetentionHours   int
}

func Load() (*Config, error) {
	_ = godotenv.Load()

	cfg := &Config{
		Port:             getEnv("PORT", "8080"),
		DatabaseURL:      getEnv("DATABASE_URL", ""),
		InviteCode:       getEnv("INVITE_CODE", ""),
		SMSProvider:      getEnv("SMS_PROVIDER", "log"),
		SMSFrom:          getEnv("SMS_FROM", getEnv("TWILIO_PHONE_NUMBER", "")),
		TwilioAccountSID: getEnv("TWILIO_ACCOUNT_SID", ""),
		TwilioAuthToken:  getEnv("TWILIO_AUTH_TOKEN", ""),
		SMSFallback:      getEnv("SMS_FALLBACK", ""),
		SMSGateURL:       getEnv("SMSGATE_URL", ""),
		SMSGateUser:      getEnv("SMSGATE_USER", ""),
		SMSGatePassword:  getEnv("SMSGATE_PASSWORD", ""),
		TermiiAPIKey:     getEnv("TERMII_API_KEY", ""),
		TermiiChannel:    getEnv("TERMII_CHANNEL", "dnd"),
		TermiiBaseURL:    getEnv("TERMII_BASE_URL", ""),
		CorridorsFile:    getEnv("CORRIDORS_FILE", ""),
		WatchdogInterval: time.Duration(getEnvInt("WATCHDOG_INTERVAL_SECONDS", 60)) * time.Second,

		RedisURL:                 getEnv("REDIS_URL", ""),
		HMACSecret:               getEnv("HMAC_SECRET", ""),
		JWTSecret:                getEnv("JWT_SECRET", ""),
		TwilioPhoneNumber:        getEnv("TWILIO_PHONE_NUMBER", ""),
		FCMCredentialsPath:       getEnv("FCM_CREDENTIALS_PATH", ""),
		MapboxToken:              getEnv("MAPBOX_TOKEN", ""),
		HeartbeatIntervalSeconds: getEnvInt("HEARTBEAT_INTERVAL_SECONDS", 180),
		HeartbeatWindowSeconds:   getEnvInt("HEARTBEAT_WINDOW_SECONDS", 600),
		LastGaspTimeoutSeconds:   getEnvInt("LASTGASP_TIMEOUT_SECONDS", 3600),
		SilentPromptSeconds:      getEnvInt("SILENT_PROMPT_SECONDS", 10),
		BlackboxRetentionHours:   getEnvInt("BLACKBOX_RETENTION_HOURS", 12),
	}
	if err := cfg.validate(); err != nil {
		return nil, err
	}
	return cfg, nil
}

func (c *Config) validate() error {
	if c.DatabaseURL == "" {
		return fmt.Errorf("DATABASE_URL is required")
	}
	if c.WatchdogInterval < 10*time.Second {
		return fmt.Errorf("WATCHDOG_INTERVAL_SECONDS must be at least 10")
	}
	return nil
}

func getEnv(key, defaultValue string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return defaultValue
}

func getEnvInt(key string, defaultValue int) int {
	if value := os.Getenv(key); value != "" {
		if intVal, err := strconv.Atoi(value); err == nil {
			return intVal
		}
	}
	return defaultValue
}

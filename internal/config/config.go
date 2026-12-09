package config

import (
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	Port                      int
	DatabaseURL               string
	PoolSize                  int32
	XamtBaseURL               string
	XamtTimeout               time.Duration
	WebhookTimestampTolerance time.Duration
	WorkerConcurrency         int
	WorkerPollInterval        time.Duration
	OpsToken                  string
	NomioServiceKeyID         string
	NomioServiceSecret        string
	NomioServiceKeys          map[string]string

	PruneEnabled           bool
	PruneInterval          time.Duration
	PruneBatchSize         int
	PruneEventRetention    time.Duration
	PruneLogRetention      time.Duration
	PruneOutboundRetention time.Duration
}

func Load() (Config, error) {
	dbURL := nonEmptyEnv("DATABASE_URL")
	if dbURL == "" {
		return Config{}, fmt.Errorf("environment variable DATABASE_URL is missing")
	}

	concurrency := parseIntEnv("WORKER_CONCURRENCY", 0)
	if concurrency <= 0 {
		concurrency = parseIntEnv("OBAN_QUEUE_CONCURRENCY", 10)
	}

	nomioKeyID := nonEmptyEnv("XAMT_SERVICE_KEY_ID")
	nomioSecret := nonEmptyEnv("XAMT_SERVICE_SECRET")
	nomioKeys := parseServiceKeys(nonEmptyEnv("XAMT_SERVICE_KEYS"))

	if (nomioKeyID != "" || nomioSecret != "" || len(nomioKeys) > 0) && nomioKeyID == "" {
		nomioKeyID = "nomio-v1"
	}

	defaultRetentionDays := parseIntEnv("PRUNE_RETENTION_DAYS", 7)
	eventRetentionDays := parseIntEnv("PRUNE_EVENT_RETENTION_DAYS", defaultRetentionDays)
	logRetentionDays := parseIntEnv("PRUNE_LOG_RETENTION_DAYS", defaultRetentionDays)
	outboundRetentionDays := parseIntEnv("PRUNE_OUTBOUND_RETENTION_DAYS", defaultRetentionDays)

	return Config{
		Port:                      parseIntEnv("PORT", 4003),
		DatabaseURL:               dbURL,
		PoolSize:                  int32(parseIntEnv("POOL_SIZE", 10)),
		XamtBaseURL:               defaultString(nonEmptyEnv("XAMT_BASE_URL"), "http://127.0.0.1:4000"),
		XamtTimeout:               time.Duration(parseIntEnv("XAMT_TIMEOUT_MS", 10000)) * time.Millisecond,
		WebhookTimestampTolerance: time.Duration(parseIntEnv("WEBHOOK_TIMESTAMP_TOLERANCE", 300)) * time.Second,
		WorkerConcurrency:         concurrency,
		WorkerPollInterval:        time.Duration(parseIntEnv("WORKER_POLL_INTERVAL_MS", 500)) * time.Millisecond,
		OpsToken:                  nonEmptyEnv("OPS_TOKEN"),
		NomioServiceKeyID:         nomioKeyID,
		NomioServiceSecret:        nomioSecret,
		NomioServiceKeys:          nomioKeys,

		PruneEnabled:           parseBoolEnv("PRUNE_ENABLED", true),
		PruneInterval:          time.Duration(parseIntEnv("PRUNE_INTERVAL_MINUTES", 60)) * time.Minute,
		PruneBatchSize:         parseIntEnv("PRUNE_BATCH_SIZE", 1000),
		PruneEventRetention:    time.Duration(eventRetentionDays) * 24 * time.Hour,
		PruneLogRetention:      time.Duration(logRetentionDays) * 24 * time.Hour,
		PruneOutboundRetention: time.Duration(outboundRetentionDays) * 24 * time.Hour,
	}, nil
}

func nonEmptyEnv(key string) string {
	return strings.TrimSpace(os.Getenv(key))
}

func parseIntEnv(key string, fallback int) int {
	raw := nonEmptyEnv(key)
	if raw == "" {
		return fallback
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n <= 0 {
		return fallback
	}
	return n
}

func parseBoolEnv(key string, fallback bool) bool {
	raw := strings.ToLower(nonEmptyEnv(key))
	switch raw {
	case "true", "1", "yes", "on":
		return true
	case "false", "0", "no", "off":
		return false
	default:
		return fallback
	}
}

func defaultString(val, fallback string) string {
	if val == "" {
		return fallback
	}
	return val
}

// Accepts JSON `{"nomio-v1":"sec1"}` or comma-separated `key=value,key=value`.
func parseServiceKeys(raw string) map[string]string {
	result := make(map[string]string)
	if raw == "" {
		return result
	}

	var decoded map[string]any
	if err := json.Unmarshal([]byte(raw), &decoded); err == nil && decoded != nil {
		for k, v := range decoded {
			if s, ok := v.(string); ok && strings.TrimSpace(s) != "" {
				result[strings.TrimSpace(k)] = strings.TrimSpace(s)
			}
		}
		return result
	}

	for _, pair := range strings.Split(raw, ",") {
		pair = strings.TrimSpace(pair)
		if pair == "" {
			continue
		}
		k, v, ok := strings.Cut(pair, "=")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		v = strings.TrimSpace(v)
		if k != "" && v != "" {
			result[k] = v
		}
	}
	return result
}

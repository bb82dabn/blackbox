package config

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	Addr           string
	DataDir        string
	DBPath         string
	SecretKeyPath  string
	RecorderTokenFile string
	BaseURL        string
	MasterURL      string
	MasterToken    string
	MasterTokenFile string
	Role           string // core; fleet role is stored in DB
	Demo           bool
	DemoSeed       bool
	Version        string
	// Defaults. Per-installation retention overrides live in settings.
	RawRetention      time.Duration
	OneMinRetention   time.Duration
	FifteenRetention  time.Duration
	HourlyRetention   time.Duration
	LogRetention      time.Duration
	ProcessRetention  time.Duration
	IncidentRetention time.Duration
	SampleInterval    time.Duration
	ProcessInterval   time.Duration
	FSInterval        time.Duration
	ContainerInterval time.Duration
	FlushInterval     time.Duration
	StaleAfter        time.Duration
	UnreachableAfter  time.Duration
	MaxBodyBytes      int64
	LogPaths          []string
	ChangePaths       []string
	RootFS            string
	DockerSocket      string
	DockerEnabled     bool
	RecorderEnabled   bool
	JournalEnabled    bool
	SessionTTL        time.Duration
	SetupTokenFile    string
	SessionSecure     bool
	TrustedProxies    []string
	DirScanMaxBytes   int64
}

func env(key, def string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return def
}

func envBool(key string, def bool) bool {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return def
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		return def
	}
	return b
}

func envDur(key string, def time.Duration) time.Duration {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return def
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		return def
	}
	return d
}

func Load() Config {
	dataDir := env("BLACKBOX_DATA_DIR", "./data")
	abs, err := filepath.Abs(dataDir)
	if err == nil {
		dataDir = abs
	}
	addr := env("BLACKBOX_ADDR", "127.0.0.1:7070")
	c := Config{
		Addr:              addr,
		DataDir:           dataDir,
		DBPath:            filepath.Join(dataDir, "blackbox.db"),
		SecretKeyPath:     filepath.Join(dataDir, "secret.key"),
		RecorderTokenFile: env("BLACKBOX_RECORDER_TOKEN_FILE", filepath.Join(dataDir, "local-recorder.token")),
		BaseURL:           strings.TrimRight(env("BLACKBOX_BASE_URL", "http://"+addr), "/"),
		MasterURL:         strings.TrimRight(env("BLACKBOX_MASTER_URL", ""), "/"),
		MasterToken:       env("BLACKBOX_MASTER_TOKEN", ""),
		MasterTokenFile:   env("BLACKBOX_MASTER_TOKEN_FILE", ""),
		Role:              "serve",
		Demo:              envBool("BLACKBOX_DEMO", false),
		Version:           "0.1.0-beta.1",
		RawRetention:      7 * 24 * time.Hour,
		OneMinRetention:   30 * 24 * time.Hour,
		FifteenRetention:  180 * 24 * time.Hour,
		HourlyRetention:   365 * 24 * time.Hour,
		LogRetention:      7 * 24 * time.Hour,
		ProcessRetention:  7 * 24 * time.Hour,
		IncidentRetention: 365 * 24 * time.Hour,
		SampleInterval:    envDur("BLACKBOX_SAMPLE_INTERVAL", 5*time.Second),
		ProcessInterval:   envDur("BLACKBOX_PROCESS_INTERVAL", 15*time.Second),
		FSInterval:        envDur("BLACKBOX_FS_INTERVAL", 60*time.Second),
		ContainerInterval: envDur("BLACKBOX_CONTAINER_INTERVAL", 10*time.Second),
		FlushInterval:     envDur("BLACKBOX_FLUSH_INTERVAL", 5*time.Second),
		StaleAfter:        envDur("BLACKBOX_STALE_AFTER", 45*time.Second),
		UnreachableAfter:  envDur("BLACKBOX_UNREACHABLE_AFTER", 90*time.Second),
		MaxBodyBytes:      4 << 20,
		RootFS:            env("BLACKBOX_ROOT", "/"),
		DockerSocket:      env("BLACKBOX_DOCKER_SOCKET", "/var/run/docker.sock"),
		DockerEnabled:     envBool("BLACKBOX_DOCKER_ENABLED", true),
		RecorderEnabled:   envBool("BLACKBOX_RECORDER_ENABLED", true),
		JournalEnabled:    envBool("BLACKBOX_JOURNAL_ENABLED", false),
		SessionTTL:        envDur("BLACKBOX_SESSION_TTL", 7*24*time.Hour),
		SetupTokenFile:    env("BLACKBOX_SETUP_TOKEN_FILE", filepath.Join(dataDir, "setup.token")),
		SessionSecure:     envBool("BLACKBOX_SESSION_SECURE", false),
		DirScanMaxBytes:   4 << 20,
	}
	for _, key := range []string{"BLACKBOX_CHANGE_PATHS"} {
		if p := env(key, ""); p != "" {
			for _, x := range strings.Split(p, ",") {
				if x = strings.TrimSpace(x); x != "" {
					c.ChangePaths = append(c.ChangePaths, x)
				}
			}
		}
	}
	if p := env("BLACKBOX_TRUSTED_PROXIES", ""); p != "" {
		for _, x := range strings.Split(p, ",") {
			if x = strings.TrimSpace(x); x != "" {
				c.TrustedProxies = append(c.TrustedProxies, x)
			}
		}
	}
	if p := env("BLACKBOX_LOG_PATHS", ""); p != "" {
		for _, s := range strings.Split(p, ",") {
			if s = strings.TrimSpace(s); s != "" {
				c.LogPaths = append(c.LogPaths, s)
			}
		}
	}
	return c
}

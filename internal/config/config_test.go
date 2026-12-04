package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/samber/do/v2"
	"gorm.io/gorm"
)

func TestAppDataDirectoryUsesOverride(t *testing.T) {
	expected := filepath.Join(t.TempDir(), "dev-data")
	t.Setenv(dataDirectoryEnv, expected)

	actual, err := appDataDirectory()
	if err != nil {
		t.Fatalf("resolve app data directory: %v", err)
	}
	if actual != expected {
		t.Fatalf("data directory = %q, want %q", actual, expected)
	}
}

func TestAppDataDirectoryNormalizesRelativeOverride(t *testing.T) {
	t.Setenv(dataDirectoryEnv, filepath.Join("testdata", "dev", "..", "dev"))
	expected, err := filepath.Abs(filepath.Join("testdata", "dev"))
	if err != nil {
		t.Fatalf("resolve expected path: %v", err)
	}

	actual, err := appDataDirectory()
	if err != nil {
		t.Fatalf("resolve app data directory: %v", err)
	}
	if actual != expected {
		t.Fatalf("data directory = %q, want %q", actual, expected)
	}
}

func TestInitRegistersSQLite(t *testing.T) {
	dataDir := t.TempDir()
	t.Setenv(dataDirectoryEnv, dataDir)
	injector := do.New()

	if err := Init(injector); err != nil {
		t.Fatalf("initialize config: %v", err)
	}
	store, err := do.Invoke[StoreConfig](injector)
	if err != nil {
		t.Fatalf("resolve store config: %v", err)
	}
	if store.DatabasePath != filepath.Join(dataDir, "syncnest.db") {
		t.Fatalf("database path = %q", store.DatabasePath)
	}
	database, err := do.Invoke[*gorm.DB](injector)
	if err != nil {
		t.Fatalf("resolve SQLite database: %v", err)
	}
	sqlDB, err := database.DB()
	if err != nil {
		t.Fatalf("resolve database connection: %v", err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	if _, err := os.Stat(store.DatabasePath); err != nil {
		t.Fatalf("database file was not created: %v", err)
	}
}

func TestInitRegistersApplicationServerAndUpdateConfig(t *testing.T) {
	t.Setenv(dataDirectoryEnv, t.TempDir())
	t.Setenv(serverURLEnv, " https://sync.example.com/ ")
	t.Setenv(accessTokenEnv, " access-token ")
	t.Setenv(githubTokenEnv, " github-token ")
	injector := do.New()

	if err := Init(injector); err != nil {
		t.Fatalf("initialize config: %v", err)
	}
	appConfig, err := do.Invoke[AppConfig](injector)
	if err != nil {
		t.Fatalf("resolve application config: %v", err)
	}
	if appConfig.Name != ApplicationName || appConfig.ProductIdentifier != ProductIdentifier {
		t.Fatalf("application config = %#v", appConfig)
	}
	serverConfig, err := do.Invoke[ServerConfig](injector)
	if err != nil {
		t.Fatalf("resolve server config: %v", err)
	}
	if serverConfig.URL != "https://sync.example.com/" || serverConfig.AccessToken != "access-token" {
		t.Fatalf("server config = %#v", serverConfig)
	}
	updateConfig, err := do.Invoke[UpdateConfig](injector)
	if err != nil {
		t.Fatalf("resolve update config: %v", err)
	}
	if updateConfig.Repository != "syncnest-io/syncnest-desktop" ||
		updateConfig.Token != "github-token" || updateConfig.ChecksumAsset != "SHA256SUMS" {
		t.Fatalf("update config = %#v", updateConfig)
	}
}

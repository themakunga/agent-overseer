package opencode

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
)

func configuredModels(ctx context.Context) map[string]*modelStat {
	models := make(map[string]*modelStat)
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		return models
	}
	defer func() { _ = db.Close() }()

	configHome := os.Getenv("XDG_CONFIG_HOME")
	if configHome == "" {
		if home, err := os.UserHomeDir(); err == nil {
			configHome = filepath.Join(home, ".config")
		}
	}
	var paths []string
	for _, dir := range []string{filepath.Join(configHome, "opencode"), ".", ".opencode", os.Getenv("OPENCODE_CONFIG_DIR")} {
		if dir != "" {
			paths = append(paths, filepath.Join(dir, "opencode.json"), filepath.Join(dir, "opencode.jsonc"))
		}
	}
	if path := os.Getenv("OPENCODE_CONFIG"); path != "" {
		paths = append(paths, path)
	}
	for _, path := range paths {
		if data, err := os.ReadFile(path); err == nil { //nolint:gosec // OpenCode config paths are selected by the local user.
			addConfiguredModels(ctx, db, string(data), models)
		}
	}
	if data := os.Getenv("OPENCODE_CONFIG_CONTENT"); data != "" {
		addConfiguredModels(ctx, db, data, models)
	}
	return models
}

func addConfiguredModels(ctx context.Context, db *sql.DB, config string, models map[string]*modelStat) {
	// SQLite's JSON parser accepts comments and trailing commas in OpenCode's JSONC files.
	rows, err := db.QueryContext(ctx, `SELECT key FROM json_each(?, '$.provider.local.models') WHERE type = 'object'`, config)
	if err != nil {
		return
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil && id != "" {
			models[id] = &modelStat{}
		}
	}
}

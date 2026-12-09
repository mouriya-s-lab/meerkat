package agyauth

import "path/filepath"

const (
	cliAppDir         = "antigravity-cli"
	acpAppDir         = "antigravity-acp"
	tokenFileName     = "antigravity-oauth-token"
	acpTokenFileName  = "acp_token.json"
	authStateFileName = "acp-auth-state.json"
	loggedOutFileName = "logged-out"
	settingsFileName  = "settings.json"
	maxCodeLen        = 4096
)

type Config struct{ Bin, DataDir string }

func tokenPath(dataDir string) string {
	return filepath.Join(dataDir, cliAppDir, tokenFileName)
}

func loggedOutPath(dataDir string) string {
	return filepath.Join(dataDir, acpAppDir, loggedOutFileName)
}

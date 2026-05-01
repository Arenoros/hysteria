//go:build windows

package cmd

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"gopkg.in/natefinch/lumberjack.v2"
)

// newFileLogger builds a zap logger that writes to logFile with size-based rotation.
// level + format use the same names as the existing CLI flags ("debug"/"info"/... and "console"/"json").
func newFileLogger(logFile, level, format string, maxSizeMB, maxBackups int) (*zap.Logger, error) {
	lvl, ok := logLevelMap[strings.ToLower(level)]
	if !ok {
		return nil, fmt.Errorf("unsupported log level: %s", level)
	}
	encCfg, ok := logFormatMap[strings.ToLower(format)]
	if !ok {
		return nil, fmt.Errorf("unsupported log format: %s", format)
	}
	// File output cannot use color codes — strip them when format=console.
	if strings.ToLower(format) == "console" {
		encCfg.EncodeLevel = zapcore.CapitalLevelEncoder
	}
	if err := os.MkdirAll(filepath.Dir(logFile), 0o755); err != nil {
		return nil, fmt.Errorf("create log dir: %w", err)
	}
	if maxSizeMB <= 0 {
		maxSizeMB = defaultLogMaxSizeMB
	}
	if maxBackups <= 0 {
		maxBackups = defaultLogMaxBackups
	}
	rot := &lumberjack.Logger{
		Filename:   logFile,
		MaxSize:    maxSizeMB,
		MaxBackups: maxBackups,
		MaxAge:     30,
		Compress:   false,
	}
	var enc zapcore.Encoder
	if strings.ToLower(format) == "json" {
		enc = zapcore.NewJSONEncoder(encCfg)
	} else {
		enc = zapcore.NewConsoleEncoder(encCfg)
	}
	core := zapcore.NewCore(enc, zapcore.AddSync(rot), zap.NewAtomicLevelAt(lvl))
	return zap.New(core), nil
}

// installFileLogger replaces the package-level `logger` with a file-backed one.
// Returns the previous logger so it can be restored if needed.
func installFileLogger(logFile, level, format string, maxSizeMB, maxBackups int) (*zap.Logger, error) {
	l, err := newFileLogger(logFile, level, format, maxSizeMB, maxBackups)
	if err != nil {
		return nil, err
	}
	prev := logger
	logger = l
	return prev, nil
}

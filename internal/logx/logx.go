// Package logx 提供统一的日志初始化（文本 / JSON、可写文件）。
package logx

import (
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
)

// Config 日志配置。
type Config struct {
	Level  string `json:"level"`  // debug | info | warn | error，默认 info
	Format string `json:"format"` // text | json，默认 text
	File   string `json:"file"`   // 为空则写 stderr；可为相对/绝对路径
}

// DefaultConfig 返回默认日志配置。
func DefaultConfig() Config {
	return Config{Level: "info", Format: "text"}
}

// New 创建带级别与输出目标的 slog.Logger。
// 返回的 cleanup 必须在进程退出前调用，用于关闭日志文件。
func New(cfg Config) (*slog.Logger, func()) {
	level := parseLevel(cfg.Level)

	writers := []io.Writer{os.Stderr}
	var closer io.Closer
	if cfg.File != "" {
		if dir := filepath.Dir(cfg.File); dir != "" && dir != "." {
			_ = os.MkdirAll(dir, 0o755)
		}
		f, err := os.OpenFile(cfg.File, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
		if err == nil {
			writers = append(writers, f)
			closer = f
		} else {
			os.Stderr.WriteString("log file open failed: " + err.Error() + "\n")
		}
	}

	out := io.MultiWriter(writers...)
	var handler slog.Handler
	if strings.EqualFold(strings.TrimSpace(cfg.Format), "json") {
		handler = slog.NewJSONHandler(out, &slog.HandlerOptions{Level: level})
	} else {
		handler = slog.NewTextHandler(out, &slog.HandlerOptions{Level: level})
	}
	logger := slog.New(handler)
	slog.SetDefault(logger)

	cleanup := func() {
		if closer != nil {
			_ = closer.Close()
		}
	}
	return logger, cleanup
}

// ParseLevel 把字符串转成 slog.Level，供测试与命令行参数复用。
func ParseLevel(s string) slog.Level { return parseLevel(s) }

func parseLevel(s string) slog.Level {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "debug":
		return slog.LevelDebug
	case "warn", "warning":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	default:
		return slog.LevelInfo
	}
}

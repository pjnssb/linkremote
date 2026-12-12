// linkremote-server 是自建服务器入口：一个二进制同时提供信令、设备注册、STUN 推荐与内建 TURN。
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"linkremote/internal/config"
	"linkremote/internal/logx"
	"linkremote/internal/version"
	"linkremote/server"
)

func main() {
	var (
		cfgPath   = flag.String("config", "configs/server.json", "服务器配置文件路径")
		gen       = flag.Bool("gen", false, "生成默认配置文件后退出（不覆盖已有文件）")
		listen    = flag.String("listen", "", "覆盖 HTTP/WS 监听地址，例如 0.0.0.0:8080")
		accessKey = flag.String("access-key", "", "覆盖访问密钥（空字符串表示开放访问）")
		publicURL = flag.String("public-url", "", "覆盖对外访问地址（用于展示与 TURN 配置）")
		turnHost  = flag.String("turn-public", "", "覆盖 TURN 对外主机名/IP")
		logLevel  = flag.String("log-level", "", "覆盖日志级别 debug/info/warn/error")
		printVer  = flag.Bool("version", false, "打印版本后退出")
	)
	flag.Parse()

	if *printVer {
		fmt.Printf("%s %s（协议 v%d）\n", version.NameCN, version.Version, version.ProtocolVersion)
		return
	}

	cfg, err := config.LoadServer(*cfgPath)
	if err != nil {
		if *gen {
			cfg = ptr(config.DefaultServer())
			if err := config.Save(*cfgPath, cfg); err != nil {
				fatal("写入默认配置失败: %v", err)
			}
			fmt.Printf("已生成默认配置: %s\n", *cfgPath)
			return
		}
		fatal("读取配置失败: %v\n提示：使用 -gen 生成默认配置，或参考 configs/server.example.json 手工创建。", err)
	}
	applyOverrides(cfg, listen, accessKey, publicURL, turnHost, logLevel)

	logger, cleanup := logx.New(logx.Config{Level: cfg.Log.Level, Format: cfg.Log.Format, File: cfg.Log.File})
	defer cleanup()

	srv, err := server.New(cfg, logger)
	if err != nil {
		fatal("初始化服务器失败: %v", err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	logger.Info("version", "name", version.NameCN, "version", version.Version, "protocol", version.ProtocolVersion)
	if err := srv.Run(ctx); err != nil {
		fatal("服务器退出: %v", err)
	}
	logger.Info("服务器已退出")
}

func applyOverrides(cfg *config.Server, listen, accessKey, publicURL, turnHost, logLevel *string) {
	if *listen != "" {
		cfg.Listen = *listen
	}
	if *accessKey != "" {
		cfg.AccessKey = *accessKey
	}
	if *publicURL != "" {
		cfg.PublicURL = *publicURL
	}
	if *turnHost != "" {
		cfg.ICE.TURN.PublicHost = *turnHost
	}
	if *logLevel != "" {
		cfg.Log.Level = *logLevel
	}
}

func ptr[T any](v T) *T { return &v }

func fatal(format string, args ...any) {
	fmt.Fprintf(os.Stderr, format+"\n", args...)
	os.Exit(1)
}

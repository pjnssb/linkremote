// linkremote-host 是被控端 Agent 入口：采集编码、WebRTC、输入注入、直连与局域网发现。
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"linkremote/internal/config"
	"linkremote/internal/hostagent"
	"linkremote/internal/logx"
	"linkremote/internal/version"
)

func main() {
	var (
		cfgPath   = flag.String("config", "configs/host.json", "被控端配置文件路径")
		gen       = flag.Bool("gen", false, "生成默认配置后退出")
		serverURL = flag.String("server", "", "覆盖信令服务器地址（空字符串表示纯直连模式）")
		accessKey = flag.String("access-key", "", "覆盖服务器访问密钥")
		uiAddr    = flag.String("ui", "", "覆盖本地面板监听地址，例如 127.0.0.1:64400")
		directAdr = flag.String("direct", "", "覆盖直连监听地址，例如 0.0.0.0:64410")
		noDirect  = flag.Bool("no-direct", false, "关闭直连服务")
		ffmpeg    = flag.String("ffmpeg", "", "覆盖 ffmpeg 路径")
		deviceID  = flag.String("device-id", "", "覆盖设备识别码")
		password  = flag.String("password", "", "覆盖验证码")
		confirm   = flag.String("confirm", "", "覆盖确认模式 ask|auto|deny")
		logLevel  = flag.String("log-level", "", "覆盖日志级别")
		printVer  = flag.Bool("version", false, "打印版本后退出")
	)
	flag.Parse()

	if *printVer {
		fmt.Printf("%s Agent %s（协议 v%d）\n", version.NameCN, version.Version, version.ProtocolVersion)
		return
	}

	cfg, err := config.LoadHost(*cfgPath)
	if err != nil {
		if *gen {
			cfg = ptr(config.DefaultHost())
			if err := config.Save(*cfgPath, cfg); err != nil {
				fatal("写入默认配置失败: %v", err)
			}
			fmt.Printf("已生成默认配置: %s\n", *cfgPath)
			return
		}
		fatal("读取配置失败: %v\n提示：使用 -gen 生成默认配置，或参考 configs/host.example.json 手工创建。", err)
	}
	applyOverrides(cfg, serverURL, accessKey, uiAddr, directAdr, noDirect, ffmpeg, deviceID, password, confirm, logLevel)

	logger, cleanup := logx.New(logx.Config{Level: cfg.Log.Level, Format: cfg.Log.Format, File: cfg.Log.File})
	defer cleanup()

	agent, err := hostagent.New(cfg, logger)
	if err != nil {
		fatal("初始化被控端失败: %v", err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	fmt.Printf("==============================================\n")
	fmt.Printf("  %s 被控端已启动\n", version.NameCN)
	fmt.Printf("  设备识别码: %s\n", agent.DeviceID())
	fmt.Printf("  验证码    : %s\n", agent.Password())
	fmt.Printf("  本地面板  : http://%s/host\n", cfg.UI.Listen)
	if cfg.Direct.Enabled {
		fmt.Printf("  直连地址  : %s\n", cfg.Direct.Listen)
	}
	if cfg.ServerURL == "" {
		fmt.Printf("  运行模式  : 纯直连（未使用任何服务器）\n")
	} else {
		fmt.Printf("  信令服务器: %s\n", cfg.ServerURL)
	}
	fmt.Printf("==============================================\n")

	if err := agent.Run(ctx); err != nil {
		fatal("被控端退出: %v", err)
	}
}

func applyOverrides(cfg *config.Host, serverURL, accessKey, uiAddr, directAddr *string, noDirect *bool, ffmpeg, deviceID, password, confirm, logLevel *string) {
	if *serverURL != "" {
		cfg.ServerURL = *serverURL
	}
	if *noDirect {
		cfg.Direct.Enabled = false
	}
	if *accessKey != "" {
		cfg.AccessKey = *accessKey
	}
	if *uiAddr != "" {
		cfg.UI.Listen = *uiAddr
	}
	if *directAddr != "" {
		cfg.Direct.Listen = *directAddr
	}
	if *ffmpeg != "" {
		cfg.FFmpegPath = *ffmpeg
	}
	if *deviceID != "" {
		cfg.Device.ID = *deviceID
	}
	if *password != "" {
		cfg.Device.Password = *password
	}
	if *confirm != "" {
		cfg.Device.ConfirmMode = *confirm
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

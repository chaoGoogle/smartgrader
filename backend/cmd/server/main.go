package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"smartgrader/backend/internal/applog"
	"smartgrader/backend/internal/config"
	"smartgrader/backend/internal/db"
	"smartgrader/backend/internal/server"
)

func listLANIPv4s() []string {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	var ips []string
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, addr := range addrs {
			var ip net.IP
			switch v := addr.(type) {
			case *net.IPNet:
				ip = v.IP
			case *net.IPAddr:
				ip = v.IP
			}
			if ip == nil || ip.IsLoopback() || ip.IsLinkLocalUnicast() {
				continue
			}
			if v4 := ip.To4(); v4 != nil {
				ips = append(ips, v4.String())
			}
		}
	}
	return ips
}

func main() {
	cfg := config.Load()
	if _, err := cfg.EnsureDirectories(); err != nil {
		log.Fatalf("ensure storage directory failed: %v", err)
	}

	conn, err := db.Open(cfg.DatabaseURL)
	if err != nil {
		log.Fatalf("open sqlite database failed: %v", err)
	}
	defer func() { _ = conn.Close() }()

	srv := server.New(cfg, conn)

	listenAddr := cfg.ListenAddr()
	localURL := cfg.LocalAccessURL()

	httpServer := &http.Server{
		Addr:              listenAddr,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 15 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    1 << 20,
	}

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)

	go func() {
		applog.Infof("server", "SmartGrader 服务已启动，本机访问地址: %s", localURL)
		if cfg.Host == "" || cfg.Host == "0.0.0.0" || cfg.Host == "::" {
			for _, lanIP := range listLANIPv4s() {
				applog.Infof("server", "局域网访问地址: http://%s:%s", lanIP, cfg.Port)
			}
		}
		applog.Info("server", fmt.Sprintf("默认模型接口: %s (模型: %s)", cfg.LLMAPIBaseURL, strings.TrimSpace(cfg.LLMModelName)), "可在「引擎设置」页随时覆盖并测试连通性")
		if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("http server error: %v", err)
		}
	}()

	<-stop
	applog.Info("server", "正在关闭 SmartGrader 服务...")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := httpServer.Shutdown(ctx); err != nil {
		log.Printf("graceful shutdown error: %v", err)
	}
}

package server

import (
	"context"
	"fmt"
	"log"
	"net"
	"os"
	"os/signal"
	"sync"
	"syscall"

	"github.com/DesSolo/qwdtt/server/internal/access"
	"github.com/DesSolo/qwdtt/server/internal/admin"
	"github.com/DesSolo/qwdtt/server/internal/config"
	"github.com/DesSolo/qwdtt/server/internal/diagnostics"
	"github.com/DesSolo/qwdtt/server/internal/network"
	"github.com/DesSolo/qwdtt/server/internal/profile"
	"github.com/DesSolo/qwdtt/server/internal/raw"
	"github.com/DesSolo/qwdtt/server/internal/stats"
	"github.com/DesSolo/qwdtt/server/internal/telegram"
	"github.com/DesSolo/qwdtt/server/internal/transport"
	"github.com/DesSolo/qwdtt/server/internal/wireguard"
)

type Server struct {
	wg     wgPool
	cfg    config.Config
	access *access.Service
	meter  *stats.Meter
	diag   *diagnostics.State
	keys   *transport.KeyStore
}

func New(cfg config.Config) (*Server, error) {
	keys := transport.NewKeyStore()
	meter := stats.New()
	svc, err := access.Open(cfg.ConfigDir, cfg.MainPass, keys, meter)
	if err != nil {
		return nil, fmt.Errorf("база доступов: %w", err)
	}
	return &Server{cfg: cfg, access: svc, meter: meter, keys: keys, diag: diagnostics.New(svc.Status)}, nil
}

func Run(ctx context.Context, cfg config.Config) error {
	s, err := New(cfg)
	if err != nil {
		return err
	}
	return s.Run(ctx)
}

func (s *Server) Run(ctx context.Context) error {
	cfg := s.cfg
	natType := "Внешняя настройка"
	if s.keys.Count() == 0 {
		return fmt.Errorf("нет активных паролей для WRAP")
	}
	s.configureDiagnostics(cfg)
	keys, err := wireguard.LoadKeys(cfg.ConfigDir)
	if err != nil {
		return fmt.Errorf("ключи WireGuard: %w", err)
	}
	if cfg.ManageNetwork {
		network.EnableBBR()
	}

	wgDev, err := wireguard.Start(keys, cfg.WGPort)
	if err != nil {
		return fmt.Errorf("WireGuard: %w", err)
	}
	if cfg.ManageNetwork {
		natType = network.SetupFullConeNAT(network.WGIfaceName)
	}
	defer func() {
		wgDev.Close()
		network.RunCmdSilent("ip", "link", "del", network.WGIfaceName)
	}()
	s.access.Attach(wgDev)

	dtlsListener, err := transport.ListenDTLS(cfg.Listen, s.keys, s.diag)
	if err != nil {
		return fmt.Errorf("DTLS: %w", err)
	}
	endpoint := fmt.Sprintf("127.0.0.1:%d", cfg.WGPort)
	ctx, cancel := context.WithCancel(ctx)
	var workers sync.WaitGroup
	defer func() {
		cancel()
		workers.Wait()
		s.access.Flush()
	}()
	serveWG := func(c net.Conn) { s.handleConn(ctx, c, endpoint, keys) }
	workers.Go(func() { serveConnections(ctx, dtlsListener, serveWG) })
	if cfg.ListenDirect != "" {
		listener, err := transport.ListenPackets("direct", cfg.ListenDirect, s.keys, s.diag)
		if err != nil {
			return err
		}
		workers.Go(func() { serveConnections(ctx, listener, serveWG) })
	}
	if cfg.ListenRaw != "" {
		router, err := raw.Open(cfg.ManageNetwork, s.meter)
		if err != nil {
			return fmt.Errorf("raw router: %w", err)
		}
		defer router.Close()
		listener, err := transport.ListenPackets("raw", cfg.ListenRaw, s.keys, s.diag)
		if err != nil {
			return err
		}
		workers.Go(func() { serveConnections(ctx, listener, func(c net.Conn) { router.Handle(ctx, c, s.access, cfg.DNS) }) })
	}
	workers.Go(func() { s.meter.Run(ctx, cfg.ConfigDir, natType, s.access.Sample) })
	workers.Go(func() { s.access.Expire(ctx) })
	workers.Go(func() { s.watchReload(ctx) })
	workers.Go(func() { telegram.Run(ctx, cfg.BotToken, cfg.AdminID, s.access, s.diag) })
	workers.Go(func() { serveHTTP(ctx, cfg.Listen, profile.Handler(s.access), "", "") })
	if cfg.AdminListen != "" {
		workers.Go(func() {
			serveHTTP(ctx, cfg.AdminListen, admin.Handler(cfg.AdminToken, s.access, s.diag), cfg.AdminCert, cfg.AdminKey)
		})
	}
	log.Printf("[SERVER] Готов. DTLS: %s | WG: %s | NAT: %s", cfg.Listen, endpoint, natType)
	<-ctx.Done()
	return nil
}

func (s *Server) watchReload(ctx context.Context) {
	ch := make(chan os.Signal, 1)
	signal.Notify(ch, syscall.SIGHUP)
	defer signal.Stop(ch)
	for {
		select {
		case <-ctx.Done():
			return
		case <-ch:
			if err := s.access.Reload(); err != nil {
				log.Printf("[DB] Ошибка перезагрузки: %v", err)
			} else {
				log.Printf("[DB] База перезагружена, активных ключей: %d", s.keys.Count())
			}
		}
	}
}

func (s *Server) configureDiagnostics(cfg config.Config) {
	// Ключ диагностики (netdiag.go): без него сервер отвечает только на
	// пробы ключом пароля. Не фатально — туннель работает и так.
	if secret, err := diagnostics.LoadSecret(cfg.ConfigDir); err != nil {
		log.Printf("[DIAG] Ключ диагностики недоступен: %v", err)
	} else if err := s.diag.Configure(secret); err != nil {
		log.Printf("[DIAG] Ключ диагностики: %v", err)
	}
	s.diag.SetPort("dtls", cfg.Listen)
	if cfg.ListenDirect != "" {
		s.diag.SetPort("direct", cfg.ListenDirect)
	}
	if cfg.ListenRaw != "" {
		s.diag.SetPort("raw", cfg.ListenRaw)
	}
}

package main

import (
	"context"
	"database/sql"
	"errors"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"supalite/internal/api"
	"supalite/internal/config"
	"supalite/internal/db"
	"supalite/internal/realtime"
	"supalite/internal/schema"
)

func main() {
	cfg := config.Load()

	conn, err := db.Open(cfg.DBPath)
	if err != nil {
		log.Fatalf("open db: %v", err)
	}
	defer conn.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := db.BootstrapMetadata(ctx, conn); err != nil {
		log.Fatalf("bootstrap metadata: %v", err)
	}

	schemaSvc := schema.NewService(conn)
	if _, err := schemaSvc.Refresh(ctx); err != nil {
		log.Printf("initial schema refresh failed: %v", err)
	}

	hub := realtime.NewHub()
	apiHandler := api.NewHandler(conn, schemaSvc, hub, cfg.DBPath)

	router := chi.NewRouter()
	router.Use(middleware.RequestID)
	router.Use(middleware.RealIP)
	router.Use(middleware.Logger)
	router.Use(middleware.Recoverer)

	if cfg.EnableRESTAPI {
		router.Mount("/api", apiHandler.Routes())
	}
	router.Handle("/*", staticHandler())

	server := &http.Server{
		Addr:              net.JoinHostPort(cfg.BindHost, cfg.Port),
		Handler:           router,
		ReadHeaderTimeout: 5 * time.Second,
	}

	go func() {
		log.Printf("supalite listening on %s", server.Addr)
		logNetworkURLs(cfg.Port)
		if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("http server: %v", err)
		}
	}()

	waitForShutdown(server, conn)
}

func logNetworkURLs(port string) {
	log.Printf("local UI: http://localhost:%s", port)
	ifaces, err := net.Interfaces()
	if err != nil {
		return
	}
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, addr := range addrs {
			ipNet, ok := addr.(*net.IPNet)
			if !ok {
				continue
			}
			ip := ipNet.IP.To4()
			if ip == nil {
				continue
			}
			log.Printf("network UI: http://%s:%s", ip.String(), port)
		}
	}
}

func staticHandler() http.Handler {
	fs := http.FileServer(http.Dir("ui/dist"))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" || r.URL.Path == "/index.html" {
			http.ServeFile(w, r, "ui/dist/index.html")
			return
		}
		if _, err := os.Stat("ui/dist" + r.URL.Path); err != nil {
			http.ServeFile(w, r, "ui/dist/index.html")
			return
		}
		fs.ServeHTTP(w, r)
	})
}

func waitForShutdown(server *http.Server, conn *sql.DB) {
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	<-stop

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	_ = server.Shutdown(ctx)
	_ = conn.Close()
	log.Println("supalite stopped")
}

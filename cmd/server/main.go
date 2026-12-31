package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/x-factor-machine/quicktask/config"
	"github.com/x-factor-machine/quicktask/internal/database"
	"github.com/x-factor-machine/quicktask/internal/handlers"
	"github.com/x-factor-machine/quicktask/internal/middleware"
	"github.com/x-factor-machine/quicktask/internal/repositories"
	"github.com/x-factor-machine/quicktask/internal/usecases"
)

func main() {

	cfg := config.LoadConfig()

	publicKey, err := middleware.LoadRSAPublicKey(cfg.JWTPublicKeyPath)
	if err != nil {
		log.Fatalf("❌ Failed to load JWT public key: %v", err)
	}

	client, db, err := database.ConnectMongoDB(cfg.MongoURI, cfg.MongoDB)
	if err != nil {
		log.Fatalf("❌ Failed to connect to MongoDB: %v", err)
	}

	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = client.Disconnect(ctx)
	}()

	userRepo := repositories.NewMongoUserRepository(db, "users")
	userUseCase := &usecases.UserUseCase{
		UserRepo:  userRepo,
		Encrypter: &usecases.BcryptEncrypter{},
	}

	r := chi.NewRouter()

	userHandler := handlers.RegisterUserHandler(userUseCase)

	// Health endpoints (no auth): liveness is always OK while the process
	// serves HTTP; readiness pings MongoDB.
	r.Get("/health", handlers.HealthHandler())
	r.Get("/ready", handlers.ReadinessHandler(func(ctx context.Context) error {
		return client.Ping(ctx, nil)
	}))

	r.Group(func(protected chi.Router) {
		protected.Use(middleware.JWTAuth(middleware.JWTConfig{
			PublicKey: publicKey,
			Issuer:    cfg.JWTIssuer,
			Audience:  cfg.JWTAudience,
		}))
		protected.Post("/v1/users", userHandler)
	})

	server := &http.Server{
		Addr:    ":" + cfg.Port,
		Handler: r,
	}

	go func() {
		log.Printf("🚀 Starting server on port %s", cfg.Port)
		if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("❌ ListenAndServe: %v", err)
		}
	}()

	quit := make(chan os.Signal, 1)
	signal.Notify(quit, os.Interrupt, syscall.SIGTERM)
	<-quit
	log.Println("🛑 Shutting down server...")

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := server.Shutdown(ctx); err != nil {
		log.Fatalf("❌ Server Shutdown Failed:%+v", err)
	}

}

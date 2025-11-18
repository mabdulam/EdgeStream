package main

import (
	"context"
	"fmt"
	"net"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/yourusername/edgestream/internal/api"
	"github.com/yourusername/edgestream/internal/cache"
	"github.com/yourusername/edgestream/internal/db"
	"github.com/yourusername/edgestream/internal/logger"
	"github.com/yourusername/edgestream/internal/ratelimit"
	pb "github.com/yourusername/edgestream/proto/gen/go"

	"github.com/joho/godotenv"
	"google.golang.org/grpc"
	"google.golang.org/grpc/reflection"
)

func main() {
	// Load environment variables
	_ = godotenv.Load()

	// Initialize structured logger
	log := logger.NewLogger()
	log.Info("Starting EdgeStream server...")

	// Get configuration from environment
	grpcPort := getEnv("GRPC_PORT", "50051")
	dbHost := getEnv("DB_HOST", "localhost")
	dbPort := getEnv("DB_PORT", "5432")
	dbName := getEnv("DB_NAME", "edgestream")
	dbUser := getEnv("DB_USER", "postgres")
	dbPassword := getEnv("DB_PASSWORD", "postgres")
	redisHost := getEnv("REDIS_HOST", "localhost")
	redisPort := getEnv("REDIS_PORT", "6379")

	// Initialize database connection
	dbConnStr := fmt.Sprintf("host=%s port=%s user=%s password=%s dbname=%s sslmode=disable",
		dbHost, dbPort, dbUser, dbPassword, dbName)

	database, err := db.NewDatabase(dbConnStr)
	if err != nil {
		log.Fatal("Failed to connect to database", "error", err)
	}
	defer database.Close()

	log.Info("Database connected successfully")

	// Initialize database schema
	if err := database.InitSchema(); err != nil {
		log.Fatal("Failed to initialize database schema", "error", err)
	}

	// Initialize Redis cache
	redisAddr := fmt.Sprintf("%s:%s", redisHost, redisPort)
	redisCache := cache.NewRedisCache(redisAddr, "", 0)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := redisCache.Ping(ctx); err != nil {
		log.Fatal("Failed to connect to Redis", "error", err)
	}
	log.Info("Redis connected successfully")

	// Initialize rate limiter
	rateLimiter := ratelimit.NewRedisRateLimiter(redisCache, 100, time.Minute)
	log.Info("Rate limiter initialized", "requests_per_window", 100, "window", "1m")

	// Create gRPC server
	grpcServer := grpc.NewServer(
		grpc.UnaryInterceptor(logger.UnaryServerInterceptor(log)),
	)

	// Register service
	metadataService := api.NewMetadataService(database, redisCache, rateLimiter, log)
	pb.RegisterMetadataServiceServer(grpcServer, metadataService)

	// Enable reflection for debugging
	reflection.Register(grpcServer)

	// Start gRPC server
	listener, err := net.Listen("tcp", fmt.Sprintf(":%s", grpcPort))
	if err != nil {
		log.Fatal("Failed to listen", "error", err, "port", grpcPort)
	}

	// Handle graceful shutdown
	go func() {
		sigCh := make(chan os.Signal, 1)
		signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
		<-sigCh

		log.Info("Shutting down gracefully...")
		grpcServer.GracefulStop()
		database.Close()
		redisCache.Close()
	}()

	log.Info("gRPC server listening", "port", grpcPort)
	if err := grpcServer.Serve(listener); err != nil {
		log.Fatal("Failed to serve", "error", err)
	}
}

func getEnv(key, defaultValue string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return defaultValue
}

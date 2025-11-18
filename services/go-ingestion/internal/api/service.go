package api

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/yourusername/edgestream/internal/cache"
	"github.com/yourusername/edgestream/internal/db"
	"github.com/yourusername/edgestream/internal/logger"
	"github.com/yourusername/edgestream/internal/ratelimit"
	pb "github.com/yourusername/edgestream/proto/gen/go"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type MetadataService struct {
	pb.UnimplementedMetadataServiceServer
	db          *db.Database
	cache       *cache.RedisCache
	rateLimiter ratelimit.RateLimiter
	logger      *logger.Logger
}

func NewMetadataService(database *db.Database, cache *cache.RedisCache, rateLimiter ratelimit.RateLimiter, log *logger.Logger) *MetadataService {
	return &MetadataService{
		db:          database,
		cache:       cache,
		rateLimiter: rateLimiter,
		logger:      log,
	}
}

func (s *MetadataService) IngestMetadata(ctx context.Context, req *pb.IngestRequest) (*pb.IngestResponse, error) {
	// Rate limiting check
	allowed, err := s.rateLimiter.Allow(ctx, "global")
	if err != nil {
		s.logger.Error("Rate limiter error", "error", err)
		return nil, status.Error(codes.Internal, "rate limiter error")
	}

	if !allowed {
		s.logger.Warn("Rate limit exceeded")
		return nil, status.Error(codes.ResourceExhausted, "rate limit exceeded")
	}

	// Validate request
	if req.MediaId == "" || req.Title == "" {
		return nil, status.Error(codes.InvalidArgument, "media_id and title are required")
	}

	// Generate unique ID
	id := uuid.New().String()

	// Create metadata object
	metadata := &db.Metadata{
		ID:              id,
		MediaID:         req.MediaId,
		Title:           req.Title,
		Description:     req.Description,
		DurationSeconds: req.DurationSeconds,
		Format:          req.Format,
		Tags:            req.Tags,
		SizeBytes:       req.SizeBytes,
		ContentType:     req.ContentType,
		CreatedAt:       time.Now(),
	}

	// Insert into database with retry logic
	err = s.retryOperation(func() error {
		return s.db.InsertMetadata(metadata)
	}, 3)

	if err != nil {
		s.logger.Error("Failed to insert metadata", "error", err, "media_id", req.MediaId)
		return nil, status.Error(codes.Internal, "failed to insert metadata")
	}

	// Cache the metadata
	cacheKey := fmt.Sprintf("metadata:%s", id)
	if err := s.cache.SetJSON(ctx, cacheKey, metadata, 15*time.Minute); err != nil {
		s.logger.Warn("Failed to cache metadata", "error", err, "id", id)
		// Don't fail the request if caching fails
	}

	s.logger.Info("Metadata ingested successfully", "id", id, "media_id", req.MediaId)

	return &pb.IngestResponse{
		Id:        id,
		Status:    "success",
		Timestamp: time.Now().Unix(),
		Message:   "Metadata ingested successfully",
	}, nil
}

func (s *MetadataService) GetMetadata(ctx context.Context, req *pb.GetRequest) (*pb.GetResponse, error) {
	if req.Id == "" {
		return nil, status.Error(codes.InvalidArgument, "id is required")
	}

	cacheKey := fmt.Sprintf("metadata:%s", req.Id)
	fromCache := false

	// Try to get from cache first
	var metadata db.Metadata
	err := s.cache.GetJSON(ctx, cacheKey, &metadata)
	if err == nil {
		fromCache = true
		s.logger.Debug("Cache hit", "id", req.Id)
	} else {
		// Cache miss, get from database
		s.logger.Debug("Cache miss", "id", req.Id)
		dbMetadata, err := s.db.GetMetadataByID(req.Id)
		if err != nil {
			s.logger.Error("Failed to get metadata", "error", err, "id", req.Id)
			return nil, status.Error(codes.NotFound, "metadata not found")
		}
		metadata = *dbMetadata

		// Cache the result
		if err := s.cache.SetJSON(ctx, cacheKey, metadata, 15*time.Minute); err != nil {
			s.logger.Warn("Failed to cache metadata", "error", err, "id", req.Id)
		}
	}

	return &pb.GetResponse{
		Id:              metadata.ID,
		MediaId:         metadata.MediaID,
		Title:           metadata.Title,
		Description:     metadata.Description,
		DurationSeconds: metadata.DurationSeconds,
		Format:          metadata.Format,
		Tags:            metadata.Tags,
		SizeBytes:       metadata.SizeBytes,
		ContentType:     metadata.ContentType,
		FromCache:       fromCache,
		CreatedAt:       metadata.CreatedAt.Unix(),
	}, nil
}

func (s *MetadataService) BatchIngest(ctx context.Context, req *pb.BatchIngestRequest) (*pb.BatchIngestResponse, error) {
	responses := make([]*pb.IngestResponse, 0, len(req.Requests))
	metadataList := make([]*db.Metadata, 0, len(req.Requests))
	successCount := int32(0)
	failureCount := int32(0)

	// Prepare all metadata entries
	for _, ingestReq := range req.Requests {
		if ingestReq.MediaId == "" || ingestReq.Title == "" {
			responses = append(responses, &pb.IngestResponse{
				Status:    "failure",
				Timestamp: time.Now().Unix(),
				Message:   "media_id and title are required",
			})
			failureCount++
			continue
		}

		id := uuid.New().String()
		metadata := &db.Metadata{
			ID:              id,
			MediaID:         ingestReq.MediaId,
			Title:           ingestReq.Title,
			Description:     ingestReq.Description,
			DurationSeconds: ingestReq.DurationSeconds,
			Format:          ingestReq.Format,
			Tags:            ingestReq.Tags,
			SizeBytes:       ingestReq.SizeBytes,
			ContentType:     ingestReq.ContentType,
			CreatedAt:       time.Now(),
		}

		metadataList = append(metadataList, metadata)
		responses = append(responses, &pb.IngestResponse{
			Id:        id,
			Status:    "success",
			Timestamp: time.Now().Unix(),
			Message:   "Metadata queued for ingestion",
		})
	}

	// Batch insert
	if len(metadataList) > 0 {
		err := s.retryOperation(func() error {
			return s.db.BatchInsertMetadata(metadataList)
		}, 3)

		if err != nil {
			s.logger.Error("Failed to batch insert metadata", "error", err, "count", len(metadataList))
			return nil, status.Error(codes.Internal, "failed to batch insert metadata")
		}

		successCount = int32(len(metadataList))
	}

	s.logger.Info("Batch ingestion completed", "total", len(req.Requests), "success", successCount, "failure", failureCount)

	return &pb.BatchIngestResponse{
		Responses:    responses,
		TotalCount:   int32(len(req.Requests)),
		SuccessCount: successCount,
		FailureCount: failureCount,
	}, nil
}

func (s *MetadataService) HealthCheck(ctx context.Context, req *pb.HealthCheckRequest) (*pb.HealthCheckResponse, error) {
	dependencies := make(map[string]string)

	// Check database
	if err := s.db.HealthCheck(); err != nil {
		dependencies["database"] = "unhealthy: " + err.Error()
	} else {
		dependencies["database"] = "healthy"
	}

	// Check Redis
	if err := s.cache.Ping(ctx); err != nil {
		dependencies["redis"] = "unhealthy: " + err.Error()
	} else {
		dependencies["redis"] = "healthy"
	}

	// Overall status
	status := "healthy"
	for _, v := range dependencies {
		if v != "healthy" {
			status = "degraded"
			break
		}
	}

	return &pb.HealthCheckResponse{
		Status:       status,
		Timestamp:    time.Now().Unix(),
		Dependencies: dependencies,
	}, nil
}

// retryOperation retries an operation with exponential backoff
func (s *MetadataService) retryOperation(operation func() error, maxRetries int) error {
	var err error
	for i := 0; i < maxRetries; i++ {
		err = operation()
		if err == nil {
			return nil
		}

		if i < maxRetries-1 {
			backoff := time.Duration(1<<uint(i)) * 100 * time.Millisecond
			s.logger.Debug("Retrying operation", "attempt", i+1, "backoff", backoff)
			time.Sleep(backoff)
		}
	}
	return err
}

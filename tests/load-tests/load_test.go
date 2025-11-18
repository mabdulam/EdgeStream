package main

import (
	"context"
	"fmt"
	"log"
	"sync"
	"sync/atomic"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	pb "github.com/yourusername/edgestream/proto/gen/go"
)

type LoadTestConfig struct {
	ServerAddress     string
	TotalRequests     int
	ConcurrentClients int
	Duration          time.Duration
}

type LoadTestResult struct {
	TotalRequests     int64
	SuccessfulRequests int64
	FailedRequests    int64
	TotalDuration     time.Duration
	Latencies         []time.Duration
}

func main() {
	config := LoadTestConfig{
		ServerAddress:     "localhost:50051",
		TotalRequests:     10000,
		ConcurrentClients: 100,
		Duration:          30 * time.Second,
	}

	fmt.Printf("Starting load test...\n")
	fmt.Printf("Server: %s\n", config.ServerAddress)
	fmt.Printf("Total Requests: %d\n", config.TotalRequests)
	fmt.Printf("Concurrent Clients: %d\n", config.ConcurrentClients)
	fmt.Printf("Duration: %s\n\n", config.Duration)

	result := runLoadTest(config)
	printResults(result)
}

func runLoadTest(config LoadTestConfig) LoadTestResult {
	var (
		totalRequests     int64
		successfulRequests int64
		failedRequests    int64
		latencies         []time.Duration
		latencyMutex      sync.Mutex
		wg                sync.WaitGroup
	)

	start := time.Now()
	requestsPerClient := config.TotalRequests / config.ConcurrentClients

	// Create gRPC connection pool
	for i := 0; i < config.ConcurrentClients; i++ {
		wg.Add(1)
		go func(clientID int) {
			defer wg.Done()

			// Create gRPC connection
			conn, err := grpc.Dial(config.ServerAddress, grpc.WithTransportCredentials(insecure.NewCredentials()))
			if err != nil {
				log.Printf("Client %d: Failed to connect: %v\n", clientID, err)
				return
			}
			defer conn.Close()

			client := pb.NewMetadataServiceClient(conn)

			// Send requests
			for j := 0; j < requestsPerClient; j++ {
				requestStart := time.Now()

				req := &pb.IngestRequest{
					MediaId:         fmt.Sprintf("media_%d_%d", clientID, j),
					Title:           fmt.Sprintf("Test Media %d-%d", clientID, j),
					Description:     "Load test metadata",
					DurationSeconds: 120,
					Format:          "mp4",
					Tags: map[string]string{
						"test":      "load_test",
						"client_id": fmt.Sprintf("%d", clientID),
					},
					SizeBytes:   1024 * 1024 * 100, // 100MB
					ContentType: "video/mp4",
				}

				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				_, err := client.IngestMetadata(ctx, req)
				cancel()

				latency := time.Since(requestStart)
				atomic.AddInt64(&totalRequests, 1)

				if err != nil {
					atomic.AddInt64(&failedRequests, 1)
					// Uncomment for detailed error logging
					// log.Printf("Client %d: Request failed: %v\n", clientID, err)
				} else {
					atomic.AddInt64(&successfulRequests, 1)
					latencyMutex.Lock()
					latencies = append(latencies, latency)
					latencyMutex.Unlock()
				}

				// Print progress every 1000 requests
				if totalRequests%1000 == 0 {
					fmt.Printf("Progress: %d/%d requests\n", totalRequests, config.TotalRequests)
				}
			}
		}(i)
	}

	wg.Wait()
	duration := time.Since(start)

	return LoadTestResult{
		TotalRequests:     totalRequests,
		SuccessfulRequests: successfulRequests,
		FailedRequests:    failedRequests,
		TotalDuration:     duration,
		Latencies:         latencies,
	}
}

func printResults(result LoadTestResult) {
	fmt.Printf("\n=== Load Test Results ===\n\n")
	fmt.Printf("Total Requests:      %d\n", result.TotalRequests)
	fmt.Printf("Successful Requests: %d\n", result.SuccessfulRequests)
	fmt.Printf("Failed Requests:     %d\n", result.FailedRequests)
	fmt.Printf("Total Duration:      %s\n", result.TotalDuration)
	fmt.Printf("Throughput:          %.2f req/s\n", float64(result.TotalRequests)/result.TotalDuration.Seconds())

	if len(result.Latencies) > 0 {
		fmt.Printf("\n=== Latency Statistics ===\n\n")

		// Sort latencies
		sortedLatencies := make([]time.Duration, len(result.Latencies))
		copy(sortedLatencies, result.Latencies)
		sortDurations(sortedLatencies)

		// Calculate percentiles
		p50 := sortedLatencies[len(sortedLatencies)*50/100]
		p95 := sortedLatencies[len(sortedLatencies)*95/100]
		p99 := sortedLatencies[len(sortedLatencies)*99/100]

		// Calculate average
		var total time.Duration
		for _, lat := range sortedLatencies {
			total += lat
		}
		avg := total / time.Duration(len(sortedLatencies))

		fmt.Printf("Average Latency:  %s\n", avg)
		fmt.Printf("Min Latency:      %s\n", sortedLatencies[0])
		fmt.Printf("Max Latency:      %s\n", sortedLatencies[len(sortedLatencies)-1])
		fmt.Printf("P50 Latency:      %s\n", p50)
		fmt.Printf("P95 Latency:      %s\n", p95)
		fmt.Printf("P99 Latency:      %s\n", p99)
	}

	errorRate := float64(result.FailedRequests) / float64(result.TotalRequests) * 100
	fmt.Printf("\nError Rate:          %.2f%%\n", errorRate)
}

func sortDurations(durations []time.Duration) {
	// Simple bubble sort (good enough for benchmarking)
	n := len(durations)
	for i := 0; i < n-1; i++ {
		for j := 0; j < n-i-1; j++ {
			if durations[j] > durations[j+1] {
				durations[j], durations[j+1] = durations[j+1], durations[j]
			}
		}
	}
}

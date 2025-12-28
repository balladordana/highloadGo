package main

import (
	"context"
	"encoding/json"
	"log"
	"math"
	"net/http"
	"os"
	"sync"

	"github.com/go-redis/redis/v8"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

type Metric struct {
	Timestamp int64   `json:"timestamp"`
	CPU       float64 `json:"cpu"`
	RPS       float64 `json:"rps"`
}

const windowSize = 50

var (
	ctx = context.Background()

	rpsWindow []float64
	mu        sync.Mutex

	metricsChan = make(chan Metric, 10000)

	redisClient *redis.Client

	httpRequests = prometheus.NewCounter(
		prometheus.CounterOpts{
			Name: "http_requests_total",
			Help: "Total HTTP requests",
		},
	)

	anomaliesDetected = prometheus.NewCounter(
		prometheus.CounterOpts{
			Name: "anomalies_total",
			Help: "Detected anomalies",
		},
	)

	currentRollingAvg = prometheus.NewGauge(
		prometheus.GaugeOpts{
			Name: "rolling_avg_rps",
			Help: "Rolling average of RPS",
		},
	)
)

func main() {
	redisClient = redis.NewClient(&redis.Options{
		Addr: getEnv("REDIS_ADDR", "localhost:6379"),
	})

	prometheus.MustRegister(httpRequests, anomaliesDetected, currentRollingAvg)

	go analyticsWorker()

	http.HandleFunc("/ingest", ingestHandler)
	http.Handle("/metrics", promhttp.Handler())

	log.Println("Service started on :8080")
	log.Fatal(http.ListenAndServe(":8080", nil))
}

func ingestHandler(w http.ResponseWriter, r *http.Request) {
	httpRequests.Inc()

	var m Metric
	if err := json.NewDecoder(r.Body).Decode(&m); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	metricsChan <- m

	logMetricRedis(m)

	w.WriteHeader(http.StatusAccepted)
}

func analyticsWorker() {
	for m := range metricsChan {
		processMetric(m)
	}
}

func processMetric(m Metric) {
	mu.Lock()
	defer mu.Unlock()

	rpsWindow = append(rpsWindow, m.RPS)
	if len(rpsWindow) > windowSize {
		rpsWindow = rpsWindow[1:]
	}

	if len(rpsWindow) < windowSize {
		return
	}

	mean, std := meanStd(rpsWindow)
	currentRollingAvg.Set(mean)

	if std > 0 {
		z := math.Abs(m.RPS-mean) / std
		if z > 2 {
			anomaliesDetected.Inc()
			log.Printf("Anomaly detected: RPS=%.2f z=%.2f\n", m.RPS, z)
		}
	}
}

func meanStd(values []float64) (mean, std float64) {
	var sum float64
	for _, v := range values {
		sum += v
	}
	mean = sum / float64(len(values))

	var variance float64
	for _, v := range values {
		variance += math.Pow(v-mean, 2)
	}
	std = math.Sqrt(variance / float64(len(values)))
	return
}

func getEnv(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func logMetricRedis(m Metric) {
	data, _ := json.Marshal(m)

	redisClient.XAdd(ctx, &redis.XAddArgs{
		Stream: "metrics_stream",
		MaxLen: 10000,
		Approx: true,
		Values: map[string]interface{}{
			"data": data,
		},
	})
}

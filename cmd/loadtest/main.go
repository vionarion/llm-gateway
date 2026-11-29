// Command loadtest is a minimal HTTP load generator used to produce real
// throughput/latency numbers for the gateway's README, as a lightweight
// stand-in for k6 in environments where it isn't installed.
package main

import (
	"bytes"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"sort"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
)

func main() {
	url := flag.String("url", "http://127.0.0.1:8081/v1/chat/completions", "gateway chat completions URL")
	apiKey := flag.String("key", "loadtest-key", "gateway API key")
	concurrency := flag.Int("c", 50, "concurrent workers")
	total := flag.Int("n", 5000, "total requests")
	unique := flag.Bool("unique", true, "send a unique prompt per request (defeats cache); false repeats one prompt")
	label := flag.String("label", "scenario", "label printed with the results")
	flag.Parse()

	client := &http.Client{Timeout: 30 * time.Second}

	var wg sync.WaitGroup
	jobs := make(chan int, *total)
	for i := 0; i < *total; i++ {
		jobs <- i
	}
	close(jobs)

	var okCount, errCount int64
	latencies := make([]time.Duration, *total)
	var idx atomic.Int64

	start := time.Now()
	for w := 0; w < *concurrency; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range jobs {
				prompt := "fixed prompt for cache testing"
				if *unique {
					prompt = "unique prompt number " + strconv.Itoa(i)
				}
				body := []byte(fmt.Sprintf(`{"model":"mock-model-a","messages":[{"role":"user","content":%q}]}`, prompt))

				t0 := time.Now()
				req, _ := http.NewRequest(http.MethodPost, *url, bytes.NewReader(body))
				req.Header.Set("Authorization", "Bearer "+*apiKey)
				req.Header.Set("Content-Type", "application/json")
				resp, err := client.Do(req)
				d := time.Since(t0)
				n := idx.Add(1) - 1
				latencies[n] = d

				if err != nil {
					atomic.AddInt64(&errCount, 1)
					continue
				}
				io.Copy(io.Discard, resp.Body)
				resp.Body.Close()
				if resp.StatusCode == 200 {
					atomic.AddInt64(&okCount, 1)
				} else {
					atomic.AddInt64(&errCount, 1)
				}
			}
		}()
	}
	wg.Wait()
	elapsed := time.Since(start)

	sort.Slice(latencies, func(i, j int) bool { return latencies[i] < latencies[j] })
	p := func(pct float64) time.Duration {
		if len(latencies) == 0 {
			return 0
		}
		i := int(pct * float64(len(latencies)-1))
		return latencies[i]
	}

	fmt.Fprintf(os.Stdout, "=== %s ===\n", *label)
	fmt.Fprintf(os.Stdout, "requests: %d  concurrency: %d  ok: %d  errors: %d\n", *total, *concurrency, okCount, errCount)
	fmt.Fprintf(os.Stdout, "wall time: %s  throughput: %.1f req/s\n", elapsed, float64(*total)/elapsed.Seconds())
	fmt.Fprintf(os.Stdout, "latency p50: %s  p90: %s  p99: %s  max: %s\n", p(0.50), p(0.90), p(0.99), latencies[len(latencies)-1])
}

package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"
)

type clusterNodeSpec struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	IP        string `json:"ip"`
	Pool      string `json:"pool"`
	PoolLabel string `json:"pool_label"`
	PoolLink  string `json:"pool_link"`
	Role      string `json:"role"`
	SSHTarget string `json:"-"` // empty means local host
}

type ClusterContainer struct {
	Name   string `json:"name"`
	Status string `json:"status"`
	Kind   string `json:"kind"` // "model" | "harness" | "service"
}

type ClusterHeavyProc struct {
	PID      int    `json:"pid"`
	RSSBytes uint64 `json:"rss_bytes"`
	Command  string `json:"command"`
}

type ClusterNodeStatus struct {
	ID             string             `json:"id"`
	Name           string             `json:"name"`
	IP             string             `json:"ip"`
	Pool           string             `json:"pool"`
	PoolLabel      string             `json:"pool_label"`
	PoolLink       string             `json:"pool_link"`
	Role           string             `json:"role"`
	MemKind        string             `json:"mem_kind,omitempty"` // "unified" | "vram"
	Online         bool               `json:"online"`
	LatencyMS      int64              `json:"latency_ms"`
	Error          string             `json:"error,omitempty"`
	MemTotalBytes  uint64             `json:"mem_total_bytes"`
	MemUsedBytes   uint64             `json:"mem_used_bytes"`
	MemAvailBytes  uint64             `json:"mem_avail_bytes"`
	DiskTotalBytes uint64             `json:"disk_total_bytes"`
	DiskUsedBytes  uint64             `json:"disk_used_bytes"`
	DiskAvailBytes uint64             `json:"disk_avail_bytes"`
	GPUName        string             `json:"gpu_name"`
	GPUUtilPct     *float64           `json:"gpu_util_pct,omitempty"`
	GPUTempC       *float64           `json:"gpu_temp_c,omitempty"`
	GPUPowerW      *float64           `json:"gpu_power_w,omitempty"`
	Load1m         float64            `json:"load_1m"`
	Load5m         float64            `json:"load_5m"`
	Load15m        float64            `json:"load_15m"`
	UptimeSec      float64            `json:"uptime_sec"`
	NetRxBytes     uint64             `json:"-"`
	NetTxBytes     uint64             `json:"-"`
	Containers     []ClusterContainer `json:"containers"`
	HeavyProcs     []ClusterHeavyProc `json:"heavy_procs"`
}

type ClusterStatusResponse struct {
	CollectedAt string              `json:"collected_at"`
	Nodes       []ClusterNodeStatus `json:"nodes"`
}

type ClusterPerfSample struct {
	Timestamp  string   `json:"timestamp"`
	Online     bool     `json:"online"`
	MemTotalGB float64  `json:"mem_total_gb"`
	MemUsedGB  float64  `json:"mem_used_gb"`
	MemAvailGB float64  `json:"mem_avail_gb"`
	MemUsedPct float64  `json:"mem_used_pct"`
	GPUUtilPct *float64 `json:"gpu_util_pct,omitempty"`
	GPUTempC   *float64 `json:"gpu_temp_c,omitempty"`
	GPUPowerW  *float64 `json:"gpu_power_w,omitempty"`
	Load1m     float64  `json:"load_1m"`
	Load5m     float64  `json:"load_5m"`
	Load15m    float64  `json:"load_15m"`
	NetRxMBps  float64  `json:"net_rx_mbps"`
	NetTxMBps  float64  `json:"net_tx_mbps"`
}

type ClusterNodePerfSeries struct {
	ID        string              `json:"id"`
	Name      string              `json:"name"`
	IP        string              `json:"ip"`
	Pool      string              `json:"pool"`
	PoolLabel string              `json:"pool_label"`
	PoolLink  string              `json:"pool_link"`
	Role      string              `json:"role"`
	MemKind   string              `json:"mem_kind,omitempty"`
	Samples   []ClusterPerfSample `json:"samples"`
}

type ClusterPerformanceResponse struct {
	CollectedAt     string                  `json:"collected_at"`
	IntervalSeconds int                     `json:"interval_seconds"`
	Nodes           []ClusterNodePerfSeries `json:"nodes"`
}

var defaultClusterNodes = []clusterNodeSpec{
	{
		ID:        "node-alpha",
		Name:      "node-alpha",
		IP:        "198.51.100.11",
		Pool:      "A",
		PoolLabel: "资源池 A · 主控集群",
		PoolLink:  "内网高速互联",
		Role:      "主控 / Head",
		SSHTarget: "",
	},
	{
		ID:        "node-beta",
		Name:      "node-beta",
		IP:        "198.51.100.12",
		Pool:      "A",
		PoolLabel: "资源池 A · 主控集群",
		PoolLink:  "内网高速互联",
		Role:      "工作节点 / Worker",
		SSHTarget: "ops@10.200.0.2",
	},
	{
		ID:        "node-gamma",
		Name:      "node-gamma",
		IP:        "198.51.100.21",
		Pool:      "B",
		PoolLabel: "资源池 B · 扩展集群",
		PoolLink:  "内网互联",
		Role:      "扩展节点",
		SSHTarget: "node-gamma",
	},
}

const (
	clusterPerfSampleInterval = 15 * time.Second
	clusterPerfMaxSamples     = 240 // 240 * 15s = 1 hour per node
)

const clusterProbeScript = `
LC_ALL=C free -b | awk '/^Mem:/ {printf "MEM\t%s\t%s\t%s\n", $2, $3, $7}'
LC_ALL=C df -B1 / | awk 'NR==2 {printf "DISK\t%s\t%s\t%s\n", $2, $3, $4}'
awk '{printf "LOAD\t%s\t%s\t%s\n", $1, $2, $3}' /proc/loadavg
awk '{printf "UPTIME\t%s\n", $1}' /proc/uptime
awk -F'[: ]+' 'NR>2 {iface=$1; if(iface=="") iface=$2; if (iface ~ /^(enP|enp|eth)/) {rx+=$2; tx+=$10}} END {printf "NET\t%.0f\t%.0f\n", rx+0, tx+0}' /proc/net/dev
nvidia-smi --query-gpu=name,utilization.gpu,temperature.gpu,power.draw --format=csv,noheader,nounits 2>/dev/null | head -n 1 | awk '{print "GPU\t" $0}'
docker ps --format '{{.Names}}\t{{.Status}}' 2>/dev/null | awk '{print "CTN\t" $0}'
ps -eo pid=,rss=,comm=,args= --sort=-rss 2>/dev/null | awk '$2 >= 1572864 {cmd=""; for(i=4;i<=NF;i++) cmd=cmd (i>4?" ":"") $i; printf "PROC\t%s\t%s\t%s\n", $1, $2*1024, substr(cmd,1,90)}' | head -n 6
`

type netPrevCounter struct {
	ts time.Time
	rx uint64
	tx uint64
}

var (
	clusterCacheMu    sync.Mutex
	clusterCacheData  *ClusterStatusResponse
	clusterCacheUntil time.Time

	clusterPerfMu       sync.RWMutex
	clusterPerfHistory  = make(map[string][]ClusterPerfSample)
	clusterPerfNetPrev  = make(map[string]netPrevCounter)
	clusterPerfLastAt   time.Time
	clusterPerfInitOnce sync.Once
)

func classifyContainerKind(name string) string {
	lower := strings.ToLower(name)
	if strings.HasPrefix(lower, "harness-") {
		return "harness"
	}
	if strings.Contains(lower, "easytier") {
		return "service"
	}
	modelHints := []string{
		"deepseek", "qwen", "llama", "mistral", "glm", "vllm", "sglang", "ollama",
	}
	for _, h := range modelHints {
		if strings.Contains(lower, h) {
			return "model"
		}
	}
	return "service"
}

func parseOptionalFloat(s string) *float64 {
	s = strings.TrimSpace(s)
	if s == "" || s == "[N/A]" || strings.EqualFold(s, "N/A") {
		return nil
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return nil
	}
	return &v
}

const gpuWorkerCount = 4

const gpuWorkerProbeScript = `
awk '{printf "LOAD\t%s\t%s\t%s\n", $1, $2, $3}' /proc/loadavg
awk '{printf "UPTIME\t%s\n", $1}' /proc/uptime
LC_ALL=C df -B1 /srv 2>/dev/null | awk 'NR==2 {printf "DISK\t%s\t%s\t%s\n", $2, $3, $4}'
nvidia-smi --query-gpu=index,pci.bus_id,name,memory.total,memory.used,memory.free,utilization.gpu,temperature.gpu,power.draw --format=csv,noheader,nounits 2>/dev/null | awk '{print "GPU\t" $0}'
nvidia-smi --query-compute-apps=gpu_bus_id,pid,process_name,used_memory --format=csv,noheader,nounits 2>/dev/null | awk '{print "APP\t" $0}'
`

func gpuWorkerRole(index int) string {
	switch index {
	case 0:
		return "GPU " + strconv.Itoa(index) + " · 保留业务 (只读监控)"
	default:
		return "GPU " + strconv.Itoa(index) + " · 受管推理卡"
	}
}

func gpuWorkerSpecs() []clusterNodeSpec {
	specs := make([]clusterNodeSpec, 0, gpuWorkerCount)
	for i := 0; i < gpuWorkerCount; i++ {
		id := "gpu-worker-gpu" + strconv.Itoa(i)
		specs = append(specs, clusterNodeSpec{
			ID:        id,
			Name:      id,
			IP:        "198.51.100.40",
			Pool:      "C",
			PoolLabel: "资源池 C · 多卡 GPU 服务器",
			PoolLink:  "SSH 加密隧道",
			Role:      gpuWorkerRole(i),
			SSHTarget: "gpu-worker",
		})
	}
	return specs
}

func probeGPUWorker(ctx context.Context) []ClusterNodeStatus {
	specs := gpuWorkerSpecs()
	results := make([]ClusterNodeStatus, len(specs))
	for i, sp := range specs {
		results[i] = ClusterNodeStatus{
			ID:         sp.ID,
			Name:       sp.Name,
			IP:         sp.IP,
			Pool:       sp.Pool,
			PoolLabel:  sp.PoolLabel,
			PoolLink:   sp.PoolLink,
			Role:       sp.Role,
			MemKind:    "vram",
			GPUName:    "NVIDIA GPU",
			Containers: []ClusterContainer{},
			HeavyProcs: []ClusterHeavyProc{},
		}
	}

	probeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	start := time.Now()
	cmd := exec.CommandContext(probeCtx, "ssh",
		"-n",
		"-o", "BatchMode=yes",
		"-o", "ConnectTimeout=3",
		"-o", "StrictHostKeyChecking=accept-new",
		"gpu-worker",
		gpuWorkerProbeScript,
	)

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	latency := time.Since(start).Milliseconds()
	if err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		if len(msg) > 140 {
			msg = msg[:140]
		}
		for i := range results {
			results[i].Online = false
			results[i].LatencyMS = latency
			results[i].Error = msg
		}
		return results
	}

	var (
		load1, load5, load15           float64
		uptimeSec                      float64
		diskTotal, diskUsed, diskAvail uint64
		busToIdx                       = make(map[string]int, gpuWorkerCount)
	)
	const mib uint64 = 1024 * 1024

	type rawApp struct {
		busID   string
		pid     int
		cmd     string
		usedMiB uint64
	}
	var apps []rawApp

	for _, line := range strings.Split(stdout.String(), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		parts := strings.Split(line, "\t")
		switch parts[0] {
		case "LOAD":
			if len(parts) >= 2 {
				load1, _ = strconv.ParseFloat(strings.TrimSpace(parts[1]), 64)
			}
			if len(parts) >= 3 {
				load5, _ = strconv.ParseFloat(strings.TrimSpace(parts[2]), 64)
			}
			if len(parts) >= 4 {
				load15, _ = strconv.ParseFloat(strings.TrimSpace(parts[3]), 64)
			}
		case "UPTIME":
			if len(parts) >= 2 {
				uptimeSec, _ = strconv.ParseFloat(strings.TrimSpace(parts[1]), 64)
			}
		case "DISK":
			if len(parts) >= 4 {
				diskTotal, _ = strconv.ParseUint(strings.TrimSpace(parts[1]), 10, 64)
				diskUsed, _ = strconv.ParseUint(strings.TrimSpace(parts[2]), 10, 64)
				diskAvail, _ = strconv.ParseUint(strings.TrimSpace(parts[3]), 10, 64)
			}
		case "GPU":
			if len(parts) >= 2 {
				fields := strings.Split(parts[1], ",")
				if len(fields) >= 9 {
					idx, parseErr := strconv.Atoi(strings.TrimSpace(fields[0]))
					if parseErr != nil || idx < 0 || idx >= len(results) {
						continue
					}
					busID := strings.ToUpper(strings.TrimSpace(fields[1]))
					busToIdx[busID] = idx
					gpuName := strings.TrimSpace(fields[2])
					memTotMiB, _ := strconv.ParseUint(strings.TrimSpace(fields[3]), 10, 64)
					memUsedMiB, _ := strconv.ParseUint(strings.TrimSpace(fields[4]), 10, 64)
					memFreeMiB, _ := strconv.ParseUint(strings.TrimSpace(fields[5]), 10, 64)

					results[idx].Online = true
					results[idx].LatencyMS = latency
					results[idx].GPUName = gpuName
					results[idx].MemTotalBytes = memTotMiB * mib
					results[idx].MemUsedBytes = memUsedMiB * mib
					results[idx].MemAvailBytes = memFreeMiB * mib
					results[idx].GPUUtilPct = parseOptionalFloat(fields[6])
					results[idx].GPUTempC = parseOptionalFloat(fields[7])
					results[idx].GPUPowerW = parseOptionalFloat(fields[8])
				}
			}
		case "APP":
			if len(parts) >= 2 {
				fields := strings.Split(parts[1], ",")
				if len(fields) >= 4 {
					busID := strings.ToUpper(strings.TrimSpace(fields[0]))
					pid, _ := strconv.Atoi(strings.TrimSpace(fields[1]))
					procName := strings.TrimSpace(fields[2])
					usedMiB, _ := strconv.ParseUint(strings.TrimSpace(fields[3]), 10, 64)
					apps = append(apps, rawApp{busID: busID, pid: pid, cmd: procName, usedMiB: usedMiB})
				}
			}
		}
	}

	for i := range results {
		results[i].Load1m = load1
		results[i].Load5m = load5
		results[i].Load15m = load15
		results[i].UptimeSec = uptimeSec
		results[i].DiskTotalBytes = diskTotal
		results[i].DiskUsedBytes = diskUsed
		results[i].DiskAvailBytes = diskAvail
	}

	for _, app := range apps {
		idx, ok := busToIdx[app.busID]
		if !ok || idx < 0 || idx >= len(results) {
			continue
		}
		results[idx].HeavyProcs = append(results[idx].HeavyProcs, ClusterHeavyProc{
			PID:      app.pid,
			RSSBytes: app.usedMiB * mib,
			Command:  app.cmd,
		})
		kind := "service"
		if idx == 0 || idx == 1 {
			kind = "model"
		}
		results[idx].Containers = append(results[idx].Containers, ClusterContainer{
			Name:   app.cmd,
			Status: strconv.FormatUint(app.usedMiB, 10) + " MiB VRAM",
			Kind:   kind,
		})
	}

	return results
}

func probeClusterNode(ctx context.Context, spec clusterNodeSpec) ClusterNodeStatus {
	st := ClusterNodeStatus{
		ID:         spec.ID,
		Name:       spec.Name,
		IP:         spec.IP,
		Pool:       spec.Pool,
		PoolLabel:  spec.PoolLabel,
		PoolLink:   spec.PoolLink,
		Role:       spec.Role,
		MemKind:    "unified",
		Containers: []ClusterContainer{},
		HeavyProcs: []ClusterHeavyProc{},
	}

	probeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	start := time.Now()
	var cmd *exec.Cmd
	if spec.SSHTarget == "" {
		cmd = exec.CommandContext(probeCtx, "bash", "-c", clusterProbeScript)
	} else {
		cmd = exec.CommandContext(probeCtx, "ssh",
			"-n",
			"-o", "BatchMode=yes",
			"-o", "ConnectTimeout=3",
			"-o", "StrictHostKeyChecking=accept-new",
			spec.SSHTarget,
			clusterProbeScript,
		)
	}

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	st.LatencyMS = time.Since(start).Milliseconds()
	if err != nil {
		st.Online = false
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		if len(msg) > 140 {
			msg = msg[:140]
		}
		st.Error = msg
		return st
	}

	st.Online = true
	for _, line := range strings.Split(stdout.String(), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		parts := strings.Split(line, "\t")
		switch parts[0] {
		case "MEM":
			if len(parts) >= 4 {
				st.MemTotalBytes, _ = strconv.ParseUint(strings.TrimSpace(parts[1]), 10, 64)
				st.MemUsedBytes, _ = strconv.ParseUint(strings.TrimSpace(parts[2]), 10, 64)
				st.MemAvailBytes, _ = strconv.ParseUint(strings.TrimSpace(parts[3]), 10, 64)
			}
		case "DISK":
			if len(parts) >= 4 {
				st.DiskTotalBytes, _ = strconv.ParseUint(strings.TrimSpace(parts[1]), 10, 64)
				st.DiskUsedBytes, _ = strconv.ParseUint(strings.TrimSpace(parts[2]), 10, 64)
				st.DiskAvailBytes, _ = strconv.ParseUint(strings.TrimSpace(parts[3]), 10, 64)
			}
		case "LOAD":
			if len(parts) >= 2 {
				st.Load1m, _ = strconv.ParseFloat(strings.TrimSpace(parts[1]), 64)
			}
			if len(parts) >= 3 {
				st.Load5m, _ = strconv.ParseFloat(strings.TrimSpace(parts[2]), 64)
			}
			if len(parts) >= 4 {
				st.Load15m, _ = strconv.ParseFloat(strings.TrimSpace(parts[3]), 64)
			}
		case "UPTIME":
			if len(parts) >= 2 {
				st.UptimeSec, _ = strconv.ParseFloat(strings.TrimSpace(parts[1]), 64)
			}
		case "NET":
			if len(parts) >= 3 {
				st.NetRxBytes, _ = strconv.ParseUint(strings.TrimSpace(parts[1]), 10, 64)
				st.NetTxBytes, _ = strconv.ParseUint(strings.TrimSpace(parts[2]), 10, 64)
			}
		case "GPU":
			if len(parts) >= 2 {
				fields := strings.Split(parts[1], ",")
				if len(fields) >= 1 {
					st.GPUName = strings.TrimSpace(fields[0])
				}
				if len(fields) >= 2 {
					st.GPUUtilPct = parseOptionalFloat(fields[1])
				}
				if len(fields) >= 3 {
					st.GPUTempC = parseOptionalFloat(fields[2])
				}
				if len(fields) >= 4 {
					st.GPUPowerW = parseOptionalFloat(fields[3])
				}
			}
		case "CTN":
			if len(parts) >= 3 {
				name := strings.TrimSpace(parts[1])
				status := strings.TrimSpace(parts[2])
				st.Containers = append(st.Containers, ClusterContainer{
					Name:   name,
					Status: status,
					Kind:   classifyContainerKind(name),
				})
			}
		case "PROC":
			if len(parts) >= 4 {
				pid, _ := strconv.Atoi(strings.TrimSpace(parts[1]))
				rss, _ := strconv.ParseUint(strings.TrimSpace(parts[2]), 10, 64)
				cmdline := strings.TrimSpace(parts[3])
				st.HeavyProcs = append(st.HeavyProcs, ClusterHeavyProc{
					PID:      pid,
					RSSBytes: rss,
					Command:  cmdline,
				})
			}
		}
	}

	return st
}

func collectAllClusterNodes(ctx context.Context) *ClusterStatusResponse {
	now := time.Now()
	nodeResults := make([]ClusterNodeStatus, len(defaultClusterNodes))
	var gpuWorkerResults []ClusterNodeStatus
	var wg sync.WaitGroup
	for i, spec := range defaultClusterNodes {
		wg.Add(1)
		go func(idx int, sp clusterNodeSpec) {
			defer wg.Done()
			nodeResults[idx] = probeClusterNode(ctx, sp)
		}(i, spec)
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		gpuWorkerResults = probeGPUWorker(ctx)
	}()
	wg.Wait()

	results := make([]ClusterNodeStatus, 0, len(nodeResults)+len(gpuWorkerResults))
	results = append(results, nodeResults...)
	results = append(results, gpuWorkerResults...)

	resp := &ClusterStatusResponse{
		CollectedAt: now.Format(time.RFC3339),
		Nodes:       results,
	}

	clusterCacheMu.Lock()
	clusterCacheData = resp
	clusterCacheUntil = time.Now().Add(6 * time.Second)
	clusterCacheMu.Unlock()

	recordClusterPerfSamples(now, results)
	return resp
}

func recordClusterPerfSamples(now time.Time, nodes []ClusterNodeStatus) {
	const gib = 1024.0 * 1024.0 * 1024.0
	const mib = 1024.0 * 1024.0
	tsStr := now.Format(time.RFC3339)

	clusterPerfMu.Lock()
	defer clusterPerfMu.Unlock()
	clusterPerfLastAt = now

	for _, n := range nodes {
		totalGB := float64(n.MemTotalBytes) / gib
		availGB := float64(n.MemAvailBytes) / gib
		usedGB := totalGB - availGB
		if usedGB < 0 {
			usedGB = 0
		}
		usedPct := 0.0
		if totalGB > 0 {
			usedPct = (usedGB / totalGB) * 100.0
		}

		var rxMBps, txMBps float64
		if n.Online && (n.NetRxBytes > 0 || n.NetTxBytes > 0) {
			if prev, ok := clusterPerfNetPrev[n.ID]; ok {
				dt := now.Sub(prev.ts).Seconds()
				if dt > 0.5 && dt < 300 {
					if n.NetRxBytes >= prev.rx {
						rxMBps = float64(n.NetRxBytes-prev.rx) / mib / dt
					}
					if n.NetTxBytes >= prev.tx {
						txMBps = float64(n.NetTxBytes-prev.tx) / mib / dt
					}
				}
			}
			clusterPerfNetPrev[n.ID] = netPrevCounter{ts: now, rx: n.NetRxBytes, tx: n.NetTxBytes}
		}

		sample := ClusterPerfSample{
			Timestamp:  tsStr,
			Online:     n.Online,
			MemTotalGB: totalGB,
			MemUsedGB:  usedGB,
			MemAvailGB: availGB,
			MemUsedPct: usedPct,
			GPUUtilPct: n.GPUUtilPct,
			GPUTempC:   n.GPUTempC,
			GPUPowerW:  n.GPUPowerW,
			Load1m:     n.Load1m,
			Load5m:     n.Load5m,
			Load15m:    n.Load15m,
			NetRxMBps:  rxMBps,
			NetTxMBps:  txMBps,
		}

		buf := append(clusterPerfHistory[n.ID], sample)
		if len(buf) > clusterPerfMaxSamples {
			buf = buf[len(buf)-clusterPerfMaxSamples:]
		}
		clusterPerfHistory[n.ID] = buf
	}
}

func startClusterPerfCollector() {
	clusterPerfInitOnce.Do(func() {
		go func() {
			// Initial sample immediately so Performance page has data right away
			ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
			collectAllClusterNodes(ctx)
			cancel()

			ticker := time.NewTicker(clusterPerfSampleInterval)
			defer ticker.Stop()
			for range ticker.C {
				c, done := context.WithTimeout(context.Background(), 8*time.Second)
				collectAllClusterNodes(c)
				done()
			}
		}()
	})
}

func (s *Server) handleAPIClusterStatus(w http.ResponseWriter, r *http.Request) {
	startClusterPerfCollector()
	forceRefresh := r.URL.Query().Get("refresh") == "1"

	clusterCacheMu.Lock()
	if !forceRefresh && clusterCacheData != nil && time.Now().Before(clusterCacheUntil) {
		cached := clusterCacheData
		clusterCacheMu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(cached)
		return
	}
	clusterCacheMu.Unlock()

	resp := collectAllClusterNodes(r.Context())
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(resp)
}

func (s *Server) handleAPIClusterPerformance(w http.ResponseWriter, r *http.Request) {
	startClusterPerfCollector()

	if r.URL.Query().Get("refresh") == "1" {
		collectAllClusterNodes(r.Context())
	} else {
		clusterPerfMu.RLock()
		empty := len(clusterPerfHistory) == 0
		clusterPerfMu.RUnlock()
		if empty {
			collectAllClusterNodes(r.Context())
		}
	}

	var afterTime time.Time
	if afterParam := strings.TrimSpace(r.URL.Query().Get("after")); afterParam != "" {
		if t, err := time.Parse(time.RFC3339, afterParam); err == nil {
			afterTime = t
		}
	}

	allSpecs := make([]clusterNodeSpec, 0, len(defaultClusterNodes)+gpuWorkerCount)
	allSpecs = append(allSpecs, defaultClusterNodes...)
	allSpecs = append(allSpecs, gpuWorkerSpecs()...)

	clusterPerfMu.RLock()
	lastAt := clusterPerfLastAt
	nodes := make([]ClusterNodePerfSeries, 0, len(allSpecs))
	for _, spec := range allSpecs {
		raw := clusterPerfHistory[spec.ID]
		filtered := make([]ClusterPerfSample, 0, len(raw))
		for _, smp := range raw {
			if !afterTime.IsZero() {
				if t, err := time.Parse(time.RFC3339, smp.Timestamp); err == nil && !t.After(afterTime) {
					continue
				}
			}
			filtered = append(filtered, smp)
		}
		memKind := "unified"
		if spec.Pool == "D" {
			memKind = "vram"
		}
		nodes = append(nodes, ClusterNodePerfSeries{
			ID:        spec.ID,
			Name:      spec.Name,
			IP:        spec.IP,
			Pool:      spec.Pool,
			PoolLabel: spec.PoolLabel,
			PoolLink:  spec.PoolLink,
			Role:      spec.Role,
			MemKind:   memKind,
			Samples:   filtered,
		})
	}
	clusterPerfMu.RUnlock()

	collected := time.Now()
	if !lastAt.IsZero() {
		collected = lastAt
	}

	resp := ClusterPerformanceResponse{
		CollectedAt:     collected.Format(time.RFC3339),
		IntervalSeconds: int(clusterPerfSampleInterval.Seconds()),
		Nodes:           nodes,
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(resp)
}

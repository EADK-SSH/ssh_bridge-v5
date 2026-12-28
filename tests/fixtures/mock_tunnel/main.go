// mock_tunnel 是 Windows/Linux 集成测试用 Tunnel 子进程夹具：
// 读取 `-c config.json`，在 127.0.0.1:<http_port> 返回 frp_ok=true 的状态 JSON。
package main

import (
	"encoding/json"
	"flag"
	"net/http"
	"os"
)

func main() {
	cfgPath := flag.String("c", "", "runtime config json")
	flag.Parse()
	raw, err := os.ReadFile(*cfgPath)
	if err != nil {
		os.Exit(2)
	}
	var cfg map[string]any
	if json.Unmarshal(raw, &cfg) != nil {
		os.Exit(2)
	}
	port := ""
	if v, ok := cfg["http_port"].(float64); ok && v > 0 {
		port = ":" + itoa(int(v))
	}
	remotePort := 28081
	if v, ok := cfg["remote_port"].(float64); ok && v > 0 {
		remotePort = int(v)
	}
	inboundPort := 28082
	if v, ok := cfg["inbound_ssh_remote_port"].(float64); ok && v > 0 {
		inboundPort = int(v)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"ok": true, "frp_ok": true, "remote_addr": "203.0.113.10",
			"remote_port": remotePort, "inbound_ssh_remote_port": inboundPort,
			"error": "", "inbound_ssh_error": "",
		})
	})
	_ = http.ListenAndServe("127.0.0.1"+port, mux)
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}


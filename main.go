// order-service：腾讯云 DevOps 高级工程师认证实战项目
//
// 这是整条交付链路的“被测对象”。后面的流水线、容器编排、
// 服务治理、监控告警，全部围绕这个服务展开。
//
// 设计上刻意保持零第三方依赖，只用标准库，原因有三个：
//  1. go build 不需要联网下载模块，CI 里构建稳定，不会被代理卡住
//  2. 镜像里不必带 vendor 目录，体积可控
//  3. 三个接口各承担一个后续阶段的职责，见下方注释
package main

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"sync/atomic"
	"time"
)

var (
	reqCount  atomic.Int64
	errCount  atomic.Int64
	startTime = time.Now()
)

// Order 订单结构。字段刻意保持简单，因为它不是重点，
// 重点是这条订单数据如何在各个阶段间流转。
type Order struct {
	OrderID string  `json:"order_id"`
	Region  string  `json:"region"`
	Amount  float64 `json:"amount"`
	Status  string  `json:"status"`
}

// 内存态数据，模拟数据库。真实项目这里换成 DB 连接，
// 但实验目的是验证交付链路，不是验证存储。
var orders = map[string]Order{
	"O1001": {"O1001", "East", 128.50, "PAID"},
	"O1002": {"O1002", "North", 259.90, "PAID"},
	"O1003": {"O1003", "South", 75.50, "SHIPPED"},
}

// newMux 构造路由表并返回。
//
// 为什么要把路由抽成一个函数，而不是直接写在 main() 里？
// 因为单元测试需要一个http.Handler来打请求。写在 main() 里的话，
// 测试只能真的去监听 8080 端口，既慢又容易撞端口。
// 抽出来之后，测试用 httptest.NewRecorder() 在内存里打请求，
// 不用起服务、不用占端口，几百毫秒跑完。
// 这就是第二阶段流水线能跑 go test 的前提。
//
// 这个改法有个正式名字：把「依赖」显式传入，而不是在函数内部
// 偷偷依赖全局状态（http.DefaultServeMux 就是一种全局状态）。
func newMux() *http.ServeMux {
	mux := http.NewServeMux()

	// /healthz —— 存活与就绪探针用。
	// 第三阶段会配 livenessProbe 和 readinessProbe 指向它。
	// 探针的意义：告诉 K8s “我这个实例能不能接流量”，
	// 而不是靠端口通不通来判断（端口通不等于服务可用）。
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		reqCount.Add(1)
		w.WriteHeader(http.StatusOK)
		fmt.Fprint(w, "ok")
	})

	// /api/orders/{id} —— 业务接口。
	// 找不到返回 404 并自增 errCount，第四阶段的限流、
	// 第五阶段的告警规则都依赖这个错误计数。
	mux.HandleFunc("/api/orders/", func(w http.ResponseWriter, r *http.Request) {
		reqCount.Add(1)
		id := r.URL.Path[len("/api/orders/"):]
		o, ok := orders[id]
		if !ok {
			errCount.Add(1)
			http.Error(w, `{"error":"order not found"}`, http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(o)
	})

	// /metrics —— 手写 Prometheus 文本格式，不引第三方库。
	// 这是刻意的：很多人以为接监控必须装 SDK，
	// 其实 Prometheus 的抓取协议就是纯文本，一个 HTTP 接口就够了。
	// 第五阶段 TCOP / Prometheus 直接抓这个端点即可。
	mux.HandleFunc("/metrics", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; version=0.0.4")
		fmt.Fprintf(w, "# HELP app_requests_total Total HTTP requests\n")
		fmt.Fprintf(w, "# TYPE app_requests_total counter\n")
		fmt.Fprintf(w, "app_requests_total %d\n", reqCount.Load())
		fmt.Fprintf(w, "# HELP app_errors_total Total HTTP errors\n")
		fmt.Fprintf(w, "# TYPE app_errors_total counter\n")
		fmt.Fprintf(w, "app_errors_total %d\n", errCount.Load())
		fmt.Fprintf(w, "# HELP app_uptime_seconds Process uptime in seconds\n")
		fmt.Fprintf(w, "# TYPE app_uptime_seconds gauge\n")
		fmt.Fprintf(w, "app_uptime_seconds %.0f\n", time.Since(startTime).Seconds())
	})

	return mux
}

func main() {
	// 端口从环境变量读，这是容器化的基本要求：
	// 镜像要能在任意环境跑，配置不能写死在代码里。
	// 第三阶段 K8s 里会用 ConfigMap 覆盖这个值。
	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}

	log.Printf("listening on :%s", port)
	if err := http.ListenAndServe(":"+port, newMux()); err != nil {
		log.Fatal(err)
	}
}

# order-service-devops

腾讯云 DevOps 高级工程师认证的实战项目。一条订单查询服务，从源码走到生产：容器化 → CI/CD 流水线 → K8s 编排 → 服务治理 → 可观测与故障演练。

**不是教程复刻，是把考纲的五个模块用同一个服务串起来。**

---

## 为什么是这五个阶段

考纲（2025-10-24 升级版）的权重分布决定了项目结构：

| 阶段 | 考纲模块 | 占比 | 本阶段做的事 |
|---|---|---|---|
| 一 | DevOps 与云原生基础 | 13% | Go 服务 + 多阶段构建 + 镜像瘦身 |
| 二 | DevOps 工具栈支撑 | 25% | 代码托管 + 流水线 + 代码扫描 + 制品库 |
| 三 | 容器与编排 | 31% | TKE 集群 + Deployment/Service/Ingress + HPA |
| 四 | 微服务 | 16% | 服务发现 + 配置中心 + 限流 + 链路追踪 |
| 五 | 云开发项目实战 | 15% | 灰度发布 + 监控告警 + 故障演练 |

容器与编排占 31%，是权重最高的一块，所以第三阶段是项目重心。DevOps 工具栈 25%，全部可以在免费额度内完成。

> 旧版考纲中的「技术中台 20% / 数据中台 10% / 人工智能 15%」已在新版全部删除，不要按旧资料复习。

---

## 服务设计

一个最小的订单查询 API，三个端点各承担一个后续阶段的职责：

| 端点 | 用途 | 后续被谁使用 |
|---|---|---|
| `GET /healthz` | 健康检查 | 第三阶段 K8s 的 liveness / readiness 探针 |
| `GET /api/orders/{id}` | 业务接口 | 第四阶段限流、第五阶段告警 |
| `GET /metrics` | Prometheus 指标 | 第五阶段监控抓取 |

**零第三方依赖**，纯 Go 标准库。这样 `go build` 不需要联网拉模块，CI 构建稳定不被代理卡住，镜像也不必带 vendor 目录。

`/metrics` 是手写的 Prometheus 文本格式：

```
# TYPE app_requests_total counter
app_requests_total 3
```

很多人以为接监控必须装 SDK，其实 Prometheus 的抓取协议就是纯文本，一个 HTTP 接口足够。这一条在手写之后就不容易忘。

---

## 快速开始

### 1. 克隆

```bash
git clone https://github.com/c15625139936-glitch/order-service-devops.git
cd order-service-devops
```

`git clone` 做两件事：把远端仓库的完整历史（含所有提交记录）复制到本地，并自动把 `origin` 这个远程地址写进 `.git/config`。之后 `git pull` / `git push` 不用再带地址。

### 2. 本地直接跑（不经容器）

```bash
go run main.go
```

`go run` 会先编译到临时目录再执行，不产生本地二进制文件。适合改代码时快速验证。

另开终端：

```bash
curl http://localhost:8080/healthz
curl http://localhost:8080/api/orders/O1001
```

`curl` 默认发 GET 请求，输出响应体。第一条返回 `ok`，第二条返回一行 JSON。

### 3. 构建「朴素版」镜像（反例）

```bash
docker build -f Dockerfile.naive -t order-service:naive .
```

拆开看每个参数：

- `docker build` 触发构建，daemon 读 Dockerfile 逐条执行。
- `-f Dockerfile.naive` 指定用哪个 Dockerfile。默认找 `Dockerfile`，这里明确指向反例文件。
- `-t order-service:naive` 打标签，格式是 `仓库名:版本号`。不写版本号默认 `latest`，生产上不要用 latest——回滚时你不知道上一版是哪个。
- `.` 是**构建上下文**，最后这个点不能省。它告诉 daemon 把当前目录打包发过去。`.dockerignore` 就是用来裁剪这个包的。

### 4. 构建「多阶段」镜像（正例）

```bash
docker build -t order-service:v1 .
```

同样是 `docker build`，但这次走默认的 `Dockerfile`。

### 5. 对比体积

```bash
docker images --format "table {{.Repository}}\t{{.Tag}}\t{{.Size}}" | grep order-service
```

`--format` 用 Go 模板控制输出列，比默认输出干净。`| grep` 过滤出本项目镜像。

实测结果（macOS / Apple Silicon arm64 / Docker Desktop 29.9.3）：

| 标签 | 大小 | 构建耗时 |
|---|---|---|
| `naive` | **1.22 GB** | 57.7s |
| `v1` | **20.4 MB** | 46.5s |

差 **60 倍**，省掉 98.3%。这个差距在生产里对应三件事：仓库存储费、每次发布的拉取时间、镜像里被暴露的攻击面。

> 注：`golang:1.22` 的 arm64 版本比 amd64 版本大得多（1.2GB vs 约 800MB），因为它带的是完整的 Debian 用户态 + gcc + Go 全量工具链和标准库源码。你在 Apple Silicon 上跑，看到的数字就是这个。

### 6. 运行

```bash
docker run -d --name order-svc -p 8080:8080 order-service:v1
```

- `-d` 后台运行（detach），不加会占住终端。
- `--name order-svc` 给容器起名。不起名只能用随机 ID 操作，很痛苦。
- `-p 8080:8080` 端口映射，格式是 `宿主机端口:容器端口`。左边是你在浏览器/curl 访问的，右边是容器里服务监听的。

### 7. 验证四个端点

```bash
curl http://localhost:8080/healthz
curl http://localhost:8080/api/orders/O1001
curl http://localhost:8080/api/orders/O9999
curl http://localhost:8080/metrics
```

第四条会看到 `app_requests_total` 的值等于前三次调用累计数——说明指标是真的在跑，不是写死的。

### 8. 验证非 root 运行

```bash
docker exec order-svc id
```

`docker exec` 在运行中的容器里执行命令。`id` 输出当前用户身份。

预期 `uid=10001(appuser)`。如果显示 `uid=0(root)`，说明 `USER appuser` 没生效，容器安全会不过。

### 9. 清理

```bash
docker stop order-svc && docker rm order-svc
docker rmi order-service:naive order-service:v1
```

`docker stop` 发 SIGTERM 等进程优雅退出，`docker rm` 删容器，`docker rmi` 删镜像。只删镜像不删容器会报错（容器还引用着）。

---

## 多阶段构建到底省了什么

| 项 | 单阶段 | 多阶段 |
|---|---|---|
| 基础镜像 | golang:1.22（arm64 实测 1.2 GB） | alpine:3.20（实测 4.09 MB 压缩包） |
| 编译工具链 | 留在镜像里 | 只存在于 builder 阶段，不进入最终镜像 |
| 源码 | 打进镜像 | 不进入最终镜像 |
| 编译缓存 | 照样固化进层（不清就 400MB+） | 留在 builder 阶段，随构建缓存一起丢弃 |
| 运行用户 | root | appuser (uid 10001) |
| 体积 | **1.22 GB** | **20.4 MB** |

三个影响逐条对应：

1. **发布速度**。每次滚动更新，每个节点都要拉镜像。1.22 GB 在弱网或跨地域拉取要几分钟，20.4 MB 几秒钟。第三阶段做滚动更新时，这个差距直接体现在发布时长上。
2. **安全**。镜像里的 Go 编译器和源码不是业务需要的东西，但一旦容器被拿下，攻击者拿到了完整工具链。运行阶段只留一个静态二进制，能做的事极少。
3. **成本**。镜像仓库按容量计费，节点本地磁盘也按容量计费。60 倍的体积差在规模化后是实打实的账单。

### 一次真实的踩坑记录

第一版 `Dockerfile.naive` 的 `RUN go build` 后面没有 `rm -rf /root/.cache`，构建在**导出镜像层**时报错：

```
failed to extract layer sha256:fd359e97...: open .../snapshots/1270/fs/root/.cache/go-build/7f/...-a: read-only file system
```

`RUN go build` 本身 30.6 秒成功，崩在 `exporting to image` 的 `unpacking` 阶段，耗时 99.3 秒后失败。原因是单阶段构建把容器内几百 MB 的 `/root/.cache/go-build` 编译缓存也固化进了镜像层，几千个小文件写 overlayfs 时崩掉。

加上 `&& rm -rf /root/.cache` 后：同一构建 57.7 秒成功，导出阶段从 99.3 秒失败降到 7.7 秒成功。

**这件事本身就是单阶段构建的罪证**：多阶段构建天然不会遇到这个问题，因为 builder 阶段的缓存根本不会进入最终镜像。

---

## 阶段二：CI/CD 流水线

对应考纲「DevOps 工具栈支撑」（25%）。完整操作手册见 **[docs/stage2-ci.md](docs/stage2-ci.md)**，这里只给结论。

**平台选型：CNB，不是 CODING。**

CODING DevOps 标准版（免费版）已于 2025-09-01 下线，全部产品 2025-09-30 停止新购。网上那些「CODING 免费版」教程全部失效。替代品 CNB（云原生构建）是考纲推荐产品，社区版微信扫码即用。

**成本：0 元。** 免费额度 160 核时/月，这条流水线单次消耗约 0.07 核时，一个月推 300 次代码用掉 21 核时，占额度 13%。

**流水线设计：一条串行流水线，四道关。**

```yaml
main:
  push:
    - name: 质量门禁与制品发布
      services: [docker]
      stages:
        - gofmt      # 1 格式
        - go vet     # 2 静态检查
        - go test    # 3 单元测试
        - docker build + push   # 4 出制品
  pull_request:
    - name: PR 质量门禁           # 只跑前 3 关，不出制品
```

三个设计决策：

1. **一条串行链，不是两条并行**。第一版拆成两条并行，因为并行省 10 秒。实测发现：质量门禁红了，镜像照样构建并推送到制品库——**坏代码污染了 `latest` 标签**，而构建状态还显示 failure，运维容易误判成「这次没发布」。改成串行后，第 3 关失败则第 4 关不执行，坏代码进不了制品库。多花 10 秒换制品干净，值得。
2. **每个 stage 写死 `image: golang:1.22`**。消灭「我本地能跑 CI 不能跑」，因为版本由配置文件决定，不由机器决定。
3. **PR 阶段不出镜像**。PR 代码没合入，构建出来的制品没人用，白烧核时。

---

## 阶段三：TKE 容器编排

对应考纲「容器与编排」（31%，五个模块里最高）。完整手册见 **[docs/stage3-tke.md](docs/stage3-tke.md)**。

**成本：约 0.46 元/小时，全程控制在 3 小时内，封顶 3 元。**

| 计费项 | 单价 |
|---|---|
| TKE 集群管理费 L5 | 0.13 元/小时 |
| CVM 标准型 S5 2核4G 按量 | 0.30 元/小时 |
| 系统盘 50GB + 流量 | 约 0.03 元/小时 |

三个省钱决策：

1. **标准集群而非 Serverless**。Serverless 便宜 0.2 元/小时，但没有节点概念，NodePort、DaemonSet、节点调度全部讲不了，砍掉一半考点。
2. **NodePort 而非 LoadBalancer**。TKE 的 LoadBalancer 会自动建 CLB，0.2 元/小时且闲置也收。
3. **Ingress 只做一次演示就删**。它必须建 CLB，1 小时内删掉只扣 0.2 元。

**六个清单文件的分工：**

| 文件 | 关键设计 |
|---|---|
| `deployment.yaml` | `maxUnavailable: 0` + `maxSurge: 1` 实现零中断滚动；readiness/liveness 双探针参数不同 |
| `service.yaml` | NodePort 30080，避开 CLB 费用 |
| `hpa.yaml` | v2 API，`behavior` 控制扩缩节奏，缩容有 300 秒稳定窗口 |
| `ingress.yaml` | 七层路由，演示后立即删除 |
| `configmap.yaml` | 端口与镜像分离，改配置不用改 Deployment |
| `namespace.yaml` | 隔离 + 便于整块清理 |

⚠️ **销毁 ≠ 关机。** CVM 关机后系统盘和公网 IP 继续计费。必须走「六项核对清单」，最后以费用中心无新增扣费为准。

### 先在本地把考点跑完，再上云验收

TKE 托管集群的管理费没有免费额度，但**这 31% 的考点不必真烧钱才能练**。策略是拆成两段：

| 阶段 | 环境 | 成本 | 能覆盖 |
|---|---|---|---|
| 练习 | 本机 kind 三节点 | **0 元，无限时长** | 清单、探针、调度、HPA、滚动更新回滚、自愈、Ingress |
| 验收 | 真 TKE 标准集群 L5 | 约 0.46 元（1 小时） | `Global Router`、CLB 自动创建、L5 规格、控制台 |

省下的不只是一块多钱，而是**试错自由**——在云上每错一次重来就是几块钱加十几分钟，在本地删掉重建成本是 0。完整过程见 **[docs/stage3-local.md](docs/stage3-local.md)**。

**kind 环境**：kind 0.33.0 / K8s v1.37.0 / 1 控制面 + 2 worker，`kind-3nodes.yaml` 里映射了 30080 宿主机端口。

**实测数据（全部来自真实跑测，非估算）：**

| 项目 | 结果 |
|---|---|
| 空跑基线 | `TARGETS` 在 1%–17% 波动，尖峰来自 readiness 5s / liveness 10s 探针 |
| HPA 扩容 | 目标 50%（=50m），压测峰值 **244%**，3 → **6**（公式算出 9，被 `maxReplicas` 截断） |
| HPA 缩容 | 6 → 5 → 4 → 3，耗时约 **8 分钟**（300s 稳定窗口 + 每 60s 缩 1 个） |
| 滚动更新 | 推坏镜像 `v999` → 新 Pod `ErrImagePull`，**旧 6 个 Pod 全存活**，curl 100% 通 |
| 自愈 | 删 Pod 后 **1 秒** ReplicaSet 补出新 Pod，40 次请求全 200 |
| 镜像入节点 | `crictl images` 显示 6.08MB（压缩口径），docker 侧约 20MB |

**三个值得记住的结论：**

1. **HPA 的 50% 是相对 `requests` 的 50%，不是 CPU 使用率**。`requests: 100m` 时目标就是 50m；若写成 10m，阈值变成 5m，任何真实流量都会瞬间打到 `maxReplicas` —— 看起来像"HPA 疯了"，其实是基准定错了。
2. **`maxUnavailable: 0` 的价值只有在发版失败时才显现**。默认 25% 会在杀旧 Pod 之后才发现新镜像拉不到，直接产生请求失败窗口；0 则是新 Pod 不 Ready 就绝不动旧 Pod。
3. **低频验证会给出虚假的安全感**。按 1 次/秒打 40 次，删 Pod 期间 40 个请求全 200，看起来"完美零中断"；但危险窗口只有几十到几百毫秒，命中概率不到 2%。真实缺口是**没有 `preStop` 钩子、`main.go` 也没接 SIGTERM 做优雅关闭**，压到 100 QPS 就会暴露。留到阶段五的故障演练里修。

---

## 目录结构

```
order-service-devops/
├── go.mod               # 模块声明，go 1.21
├── main.go              # 服务本体，零第三方依赖
├── main_test.go         # 单元测试，流水线的质量门禁用
├── Dockerfile           # 多阶段构建（生产用）
├── Dockerfile.naive     # 单阶段反例，用于体积对比
├── .cnb.yml             # CNB 流水线配置（Pipeline as Code）
├── .dockerignore        # 构建上下文排除清单
├── .gitignore           # 不入库的文件
├── kind-3nodes.yaml     # 本地 kind 三节点集群定义（含 30080 端口映射）
├── k8s/                 # K8s 编排清单
│   ├── namespace.yaml   # 命名空间
│   ├── configmap.yaml   # 配置与镜像分离
│   ├── deployment.yaml  # 三段式探针、滚动更新、资源限制
│   ├── service.yaml     # NodePort（避开 CLB 费用）
│   ├── hpa.yaml         # HPA v2，含扩缩容节奏控制
│   └── ingress.yaml     # 七层路由（演示后立即删）
├── docs/
│   ├── stage2-ci.md     # 阶段二操作手册
│   ├── stage3-local.md  # 阶段三本地验证（kind 全流程 + 实测数据）
│   └── stage3-tke.md    # 阶段三云端操作手册（含成本与销毁清单）
└── README.md
```

`Dockerfile.naive` 和 `Dockerfile` 同时存在是有意的：两个都构建一次，对比大小，比读十篇文章都直观。

---

## 关键设计决策

**为什么用 Go 而不是 Python。**
多阶段构建的教学效果在 Go 上最强烈：编译期需要工具链，运行期只需要一个静态二进制，两个阶段的产物差异是数量级的。Python 的解释器无法完全剥离，对比不明显。

**为什么 `COPY go.mod main.go ./` 而不是 `COPY . .`。**
Docker 按行计算层缓存。依赖清单单独一行，源码改动不会让依赖层失效。这个细节在第二阶段接 CI 后价值很大——构建时间从几分钟降到十几秒。

**为什么 `CGO_ENABLED=0`。**
编译出纯静态二进制，不依赖目标系统的 libc。不设这个，alpine 里跑 Go 二进制会报 `no such file or directory`（缺动态链接器），这是新手最常踩的坑。

**为什么 `CMD` 用 JSON 数组形式。**
shell 形式会包一层 `/bin/sh -c`，PID 1 变成 sh 而不是服务进程，SIGTERM 传不到服务，K8s 优雅退出会超时然后被强杀。第三阶段做滚动更新时会验证这一点。

---

## 进度

- [x] 阶段一：容器化与镜像瘦身（本地，0 元）— 实测 1.22 GB → 20.4 MB
- [x] 阶段二：CI/CD 流水线（CNB 免费额度，0 元）— 四关串行门禁，实测 0.11 核时/次
- [ ] 阶段三：TKE 容器编排 — 本地 kind 12 项验证全部通过，待上真 TKE 做 1 小时验收
- [ ] 阶段四：微服务治理
- [ ] 阶段五：可观测与故障演练

## 成本纪律

每阶段开工前先算账。阶段一完全在本地，0 元；阶段二用免费额度；阶段三起涉及云端常驻资源，做完立刻销毁。

---

## 许可

代码与文档为原创，可自由参考。认证考纲内容版权归腾讯云所有。
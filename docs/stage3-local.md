# 阶段三（本地验证）：用 kind 零成本跑完 TKE 考点

对应考纲「容器与编排」31%，五个模块里权重最高。云端操作手册见 [stage3-tke.md](stage3-tke.md)。
本文记录**在本机 kind 上把全部考点跑通**的过程、实测数据和踩过的坑。

---

## 1. 为什么先本地再上云

TKE 托管集群的管理费（L5 档 0.13 元/小时）没有免费额度，一个"标准集群 + 1 节点 + NodePort"的组合约 **0.46 元/小时**。钱不多，但按小时向上取整 + 每次试验都要重建，试错成本会累积。

更关键的不是钱，是**试错自由度**：

| 场景 | 云上 | 本地 kind |
|---|---|---|
| 清单写错了要重来 | 删集群重建，约 5 分钟 + 几块钱 | `kind delete` + `kind create`，约 40 秒，0 元 |
| 想试第三种 `maxSurge` 写法 | 每一轮都是钱 | 随便试 |
| 忘了销毁 | 0.46 元/小时 × 24 = 一天 11 元 | 关掉 Docker 就停了 |

所以策略是：**本地把 12 项验证全部跑通，云端只用 1 小时做"云上那一层壳"的验收。**

---

## 2. 环境

| 项 | 值 |
|---|---|
| kind | 0.33.0 |
| kubectl | 1.36.1（客户端）/ 1.37.0（服务端，skew 1 在支持范围内） |
| 集群 | 1 control-plane + 2 worker |
| 节点 OS | Debian GNU/Linux 13 (trixie)，kernel 7.0.14-linuxkit arm64 |
| 容器运行时 | containerd 2.3.4 |
| Docker Desktop 内存上限 | 7.75 GiB |

创建：

```bash
brew install kind kubectl
kind create cluster --name devops --config kind-3nodes.yaml
kubectl get nodes -o wide
```

`kind` = Kubernetes IN Docker。每个 `nodes` 条目是一个 Docker 容器，容器内跑真的 kubelet + containerd；`control-plane` 那个容器里额外跑 apiserver、etcd、scheduler、controller-manager。所以它是货真价实的 K8s，只是"节点"不是虚拟机。

**内存预算要先算**：3 个节点约占 2.5 GiB。Docker Desktop 上限 7.75 GiB，若同时跑着其他集群或容器栈，会挤压到 HPA 压测阶段（Pod 扩到 6 个时被 Evicted，容易误判成 HPA 出错）。

---

## 3. 把镜像送进节点

本地是 arm64，CNB 制品库里的镜像是 `linux/amd64`，直接拉会跑不起来。用阶段一的 Dockerfile 本地重建：

```bash
docker build -t order-service:v1 .
kind load docker-image order-service:v1 --name devops
```

`kind load` 的原理是把本地镜像通过 `docker save` + `ctr images import` **直接灌进节点容器的 containerd**，全程不走网络。

验证真的进去了（不要只看命令成功）：

```bash
docker exec devops-worker crictl images | grep order-service
```

输出 `docker.io/library/order-service v1 ... 6.08MB`。

**6.08MB 是压缩口径**，`docker images` 那边会显示约 20MB（解压后占盘）。同一个镜像两种口径，和阶段二 `registry 5.52 MiB` 对 `docker images 20.4 MB` 是同一回事。

---

## 4. 改清单（只改本地这一份，不进版本库）

```bash
sed -i '' 's|image: docker.cnb.cool.*|image: order-service:v1|' k8s/deployment.yaml
sed -i '' 's|imagePullPolicy: Always|imagePullPolicy: IfNotPresent|' k8s/deployment.yaml
```

两处都必须改：

- `image` 指向本地镜像
- `imagePullPolicy` 从 `Always` 改成 `IfNotPresent`。不改的话 kubelet 会去 Docker Hub 找 `order-service:v1`，那个镜像不存在，直接 `ErrImagePull`

macOS 的 `sed -i ''` 后面那个空字符串是必须的（BSD sed 把 `-i` 的参数当备份后缀）。

**实验结束用 `git checkout k8s/deployment.yaml` 还原**，仓库里那份永远指向 CNB 镜像。

---

## 5. 分批 apply（顺序有讲究）

```bash
kubectl apply -f k8s/namespace.yaml
kubectl apply -f k8s/configmap.yaml -f k8s/deployment.yaml -f k8s/service.yaml
```

**不要直接 `kubectl apply -f k8s/`**：它会按文件名首字母排序，`ingress.yaml`(i) 排在 `namespace.yaml`(n) 前面，直接报 `namespaces "order-devops" not found`。

**也不要一开始就 apply `hpa.yaml`**：集群还没装 metrics-server，HPA 会一直显示 `TARGETS: <unknown>`，看起来像清单写错了，其实是缺数据源。一次只引入一个变量。

预期：

```bash
kubectl -n order-devops get pods -o wide
```

3 个 Pod 全部 `Running 1/1`，分布是 **worker 1 个 / worker2 2 个**。control-plane 一个都没有，因为它带 `node-role.kubernetes.io/control-plane:NoSchedule` 污点。这个"打散但不均匀"的状态是后面讲拓扑分布约束的起点。

---

## 6. 四跳链路验证

```bash
curl -s localhost:30080/healthz ; echo
curl -s localhost:30080/api/orders/O1001 ; echo
```

预期：

```
ok
{"order_id":"O1001","region":"East","amount":128.5,"status":"PAID"}
```

`amount` 是 `128.5` 而不是 `128.50`——`encoding/json` 输出数字的最短表示。所以 `main_test.go` 里用浮点比较 `o.Amount != 128.50`，不能用字符串比对。

**`localhost:30080` 能通要经过四跳**：

```
宿主 Mac:30080
  → Docker 端口映射（extraPortMappings）
  → 控制面容器:30080（kube-proxy 在此监听 NodePort）
  → iptables 规则
  → 任意节点的某个 Pod:8080
```

任何一环断了都表现为"连不上"，排查时逐段验证。

---

## 7. metrics-server（HPA 的数据源）

```bash
kubectl apply -f https://github.com/kubernetes-sigs/metrics-server/releases/latest/download/components.yaml
```

**它会起不来**，日志里是：

```
E... Failed to scrape node ... x509: cannot validate certificate for 172.19.0.5
       because it doesn't contain any IP SANs
```

原因：metrics-server 要通过 HTTPS 访问每个 kubelet 的 10250 端口，而 kind 的 kubelet 用自签证书，证书里没有节点 IP 的 SAN，标准 TLS 校验必然失败。

修法：

```bash
kubectl -n kube-system patch deployment metrics-server --type=json \
  -p='[{"op":"add","path":"/spec/template/spec/containers/0/args/-","value":"--kubelet-insecure-tls"}]'
kubectl -n kube-system rollout status deploy/metrics-server
```

JSON Patch 的 `add` 到 `/-` 表示**追加到数组末尾**。Deployment 察觉 `spec.template` 变了就滚动重建 Pod，新 Pod 带上 flag 就能连上。

> ⚠️ 这个参数**只能在自签环境用**。TKE 的 kubelet 证书是正规签发的、带正确 SAN，不需要也不该加；生产环境加上它等于关掉一条中间人攻击防线。

还可以看到另一种错误：`timeout to access kubelet ... context deadline exceeded`。这个会自愈——控制面容器的 CPU 在开机阶段被 apiserver/etcd 打满，kubelet 的 `/metrics/resource` 响应超过 metrics-server 固定 10 秒的超时，丢一轮，下一轮恢复。生产集群节点多了也会出现这种"间歇性 `<unknown>`"。

验证：

```bash
kubectl top nodes
kubectl -n order-devops top pods
```

实测：

```
NAME                    CPU(cores)   CPU(%)   MEMORY(bytes)   MEMORY(%)
devops-control-plane    962m         9%       890Mi           11%
devops-worker           115m         1%       239Mi           3%
devops-worker2          102m         1%       315Mi           3%

order-service-...-6jtgf  2m    11Mi
order-service-...-h4fft  5m     8Mi
order-service-...-xd2ch  2m     8Mi
```

control-plane 的 962m 不是异常——kind 节点暴露宿主机 10 核，962m 就是 9.6% 的节点容量，控制面组件本就吃这么多。

---

## 8. HPA：空跑基线

```bash
kubectl apply -f k8s/hpa.yaml
kubectl -n order-devops get hpa -w
```

`TARGETS` 从 `<unknown>/50%` 变成 `1%/50%`，然后开始波动：

```
1% → 2% → 3% → 6% → 9% → 17% → 1% → ...
REPLICAS: 3（一直不动）
```

**这些尖峰不是业务流量**，服务此时空跑。来源有两处：

1. **探针**：readiness 每 5 秒、liveness 每 10 秒各一次 HTTP 请求，每个 Pod 每分钟约 18 次
2. **采样抖动**：metrics-server 每 15 秒抓一次瞬时值，可能撞上 GC 那一刻

`17%` 时 HPA 算 `ceil(3 × 17/50) = 1`，小于 `minReplicas: 3`，被下限兜住不动。**`minReplicas` 在这里替 HPA 吸收了一部分抖动**，这也是为什么缩容还要额外设 300 秒稳定窗口。

---

## 9. HPA：真实压测扩容

```bash
kubectl -n order-devops create deployment load --image=busybox:1.36 --replicas=4 -- \
  /bin/sh -c 'while true; do for i in $(seq 1 10); do wget -q -O- http://order-service/api/orders/O1001 >/dev/null & done; wait; done'
kubectl -n order-devops get hpa -w
```

4 个 Pod × 10 并发 = 40 并发，总吞吐约 2000–4000 RPS。

实测过程：

```
1%   → 17%  → 143%            ← load 起来，CPU 压上去
143% → 244%  同时 REPLICAS 3→6 ← HPA 算完，改 replicas
244% → 96%  → 90%             ← 6 个 Pod 分摊
```

**公式验证**：

\[
\left\lceil 3 \times \frac{143}{50} \right\rceil = \lceil 8.58 \rceil = 9
\]

算出来应该 9 个，实际只到 6——被 `maxReplicas: 6` 截断。**HPA 有三道闸**：公式算出的理想值、`minReplicas` 下限、`maxReplicas` 上限。理想值经常超出实际能力。

`244% → 96%` 这一跳偏低（理论应该 122%）：新起的 3 个 Pod 冷启动那几秒没吃满，客户端的 `wget` 连接又被 Pod 重建打断重连了一轮。

**90% 这个数字很关键**：扩容之后仍然超过 50% 目标，说明 40 并发对 6 个 Pod 依然超载，HPA 想继续扩但被 `maxReplicas` 挡住。这是真实生产里最危险的状态——超过上限就只能靠限流保命。

⚠️ **跑完立刻删，不要像练习集群那样忘掉**：

```bash
kubectl -n order-devops delete deployment load
```

一个 `while true` 的负载生成器会一直烧 CPU 到你把集群删掉为止。本次实验前就有一个三小时前留下的同类集群在空转（worker CPU 稳定 75%），删掉回收了 2.27 GiB 内存。

---

## 10. HPA：缩容为什么这么慢

删掉 load 后 `TARGETS` 秒回 1%，但 `REPLICAS` 要 **8 分钟以上**才从 6 降到 3：

```yaml
behavior:
  scaleDown:
    stabilizationWindowSeconds: 300   # 必须连续 5 分钟都低于阈值
    policies:
      - type: Pods
        value: 1
        periodSeconds: 60             # 每 60 秒最多缩 1 个
```

`6→5→4→3` 三个台阶，5 分钟观察窗 + 3 × 60 秒 = 至少 8 分钟。

**为什么不立刻缩**：流量自然波动比想象的大（空跑都有 1%–17% 的抖动）。如果看到一次 1% 就立刻缩 3 个，30 秒后流量回来又要扩 3 个，Pod 在 3 和 6 之间反复弹跳，每次都要拉镜像、初始化、预热，比不伸缩更糟。这叫**伸缩抖动**，5 分钟窗口就是在滤掉这种噪声。

扩容窗口设 0、缩容设 300，是不对称的，故意的：**扩慢了丢请求，缩快了会抖**。

---

## 11. 滚动更新：用坏镜像验证零中断

```bash
kubectl -n order-devops set image deployment/order-service order-service=order-service:v999
kubectl -n order-devops rollout status deployment/order-service --timeout=60s
```

预期卡住。此时：

```bash
kubectl -n order-devops get pods -o wide
```

```
order-service-65955fdd49-v2kqz   0/1   ErrImagePull   0   42s     ← 新 RS
order-service-68fbc9ddd7-5nkm2   1/1   Running        0   6m10s   ← 旧 RS
order-service-68fbc9ddd7-6jtgf   1/1   Running        0   11h
...（旧的 6 个全在）
```

**curl 照常返回，服务一次没断。** 这就是 `maxUnavailable: 0` 的全部价值。

如果把这里写成默认的 25%，这次发版会先杀旧 Pod 再发现新镜像拉不到，直接产生请求失败窗口；更糟的是 HPA 可能同时在缩容，很容易被误判成"扩容导致的故障"。

注意 `rollout status` 报的是 "1 out of **6** new replicas"——6 是 HPA 之前扩出来的，不是你写的 `replicas: 3`。**HPA 改的是 Deployment 的 `spec.replicas`，清单里的 3 只是初始值**。

看 Conditions：

```bash
kubectl -n order-devops describe deployment order-service | sed -n '/Conditions:/,/^Events:/p'
```

```
Available      True    MinimumReplicasAvailable
Progressing    True    NewReplicaSetAvailable
```

回滚后 `Available True` 表示可用副本数达标，旧的有效副本还在，服务没降级。

**Deployment 不会自动回滚**。它只会把 `Progressing` 标成 `False / ProgressDeadlineExceeded`（默认 10 分钟后）然后放着。自动回滚要配 CI 里的 `kubectl rollout undo` 或 Argo Rollouts。

回滚：

```bash
kubectl -n order-devops rollout undo deployment/order-service
kubectl -n order-devops rollout history deployment/order-service
```

---

## 12. revision 机制的一个坑

`rollout history` 只显示 **revision 2 和 3，没有 1**：

```
REVISION   CHANGE-CAUSE
2          <none>
3          <none>
```

机制是这样的：

```
revision 1  ←  kubectl apply（v1 模板）       RS-A
revision 2  ←  set image v999                  RS-B
revision 3  ←  rollout undo（回到 v1 模板）    复用 RS-A，但改标为 revision 3
```

`undo` **不是**"删除 revision 2、回到 revision 1"。它把 `spec.template` 改回旧模板，模板 hash 与 RS-A 相同，于是直接复用 RS-A 而不新建；但 `deployment.kubernetes.io/revision` 这个 annotation 继续递增到 3。RS-A 的标号从 1 变成 3，原编号消失。

所以 **revision 号是"模板变更次数"，不是"历史条数"**。

由此带来一个真实的坑：

```bash
# 不要执行！这会让集群回到 v999，再次 ErrImagePull
# kubectl rollout undo deployment/order-service
```

再 `undo` 一次会跳到 revision 2（那个坏镜像）。**`undo` 是在历史里跳转，不是"撤销上一次动作"**。

---

## 13. last-applied-configuration 那条警告

`rollout undo` 时会打印：

```
Warning: resource deployments/order-service was previously managed with 'kubectl apply'.
Rolling back will not update the kubectl.kubernetes.io/last-applied-configuration annotation
```

`kubectl apply` 会在对象上写一个 annotation，记录"上次 apply 的文件长什么样"，下次 apply 时做三方 diff。而 `set image`、`rollout undo` 都是**命令式**操作，直接改 `spec`，不更新这个 annotation。

结果：annotation 里还是旧内容，实际 `spec` 是新内容。下次 `kubectl apply -f k8s/deployment.yaml` 时，kubectl 会看到不该出现的差异，可能把字段改回你没料到的值。

**生产规范**：`set image` / `rollback` 只用于应急，事后一次 `kubectl apply -f` 把状态拉回声明式真相。这也是 GitOps（Argo CD / Flux）要禁止人工 `kubectl` 写入、只接受 Git 变更的原因。

---

## 14. 自愈 + 连续性一起测

```bash
(for i in $(seq 1 40); do curl -s -o /dev/null -w '%{http_code} ' localhost:30080/healthz; sleep 1; done; echo) & \
sleep 5 && \
kubectl -n order-devops delete pod $(kubectl -n order-devops get pods -l app=order-service -o name | head -1 | cut -d/ -f2) && \
kubectl -n order-devops get pods -o wide && \
wait
```

实测：**40 个 200，零失败**。被删的 Pod 在 1 秒内被补出新的（`AGE 1s`）。

**但 40 个 200 不等于真的零中断**：

| 数字 | 值 |
|---|---|
| 测试频率 | 1 次/秒 |
| 危险窗口（Endpoints 摘除到 iptables 生效） | 几十到几百毫秒 |
| 命中概率 | 约 1%–2% |
| 40 次全过的概率 | 约 50%–70% |

真实缺口确实存在：`main.go` 用的是裸 `ListenAndServe`，**没接 SIGTERM 做优雅关闭**；清单里也**没有 `preStop` hook**。压到 100 QPS 再删 Pod，必然出现 `502`。修法留到阶段五的故障演练（`http.Server.Shutdown()` + `preStop: sleep 5`）。

**这条要记住的是方法论：低频验证会给出虚假的安全感。**

---

## 15. Ingress：为什么 curl 会返回空

装 controller：

```bash
kubectl apply -f https://raw.githubusercontent.com/kubernetes/ingress-nginx/main/deploy/static/provider/kind/deploy.yaml
kubectl -n ingress-nginx rollout status deploy/ingress-nginx-controller
```

改一份本地副本（`qcloud` → `nginx`，输出到 `/tmp` 不污染仓库）：

```bash
sed 's/qcloud/nginx/' k8s/ingress.yaml > /tmp/ingress-local.yaml
kubectl apply -f /tmp/ingress-local.yaml
```

查端口：

```bash
kubectl -n ingress-nginx get svc ingress-nginx-controller
```

```
NAME                       TYPE           CLUSTER-IP     EXTERNAL-IP   PORT(S)
ingress-nginx-controller   LoadBalancer   10.96.69.100   <pending>     80:31608/TCP,443:32227/TCP
```

**两个坑：**

**坑一：`EXTERNAL-IP: <pending>` 永远不变。** `type: LoadBalancer` 的 Service 不会自己分配外部 IP，它要靠 **cloud-controller-manager** 去调用云厂商 API 申请负载均衡器，再把 IP 写回 `status.loadBalancer.ingress`。kind 里没有云可调，所以永远 pending。但 NodePort 部分（31608）照常工作。

**这一条在 TKE 里结果完全不同**：TKE 装了 CCM，建 Ingress 会自动申请一个 **CLB 实例**，几十秒后拿到真实 IP。而那个 CLB 就是 0.2 元/小时账单的来源。

**坑二：`curl localhost:31608` 返回空。** 因为 `kind-3nodes.yaml` 只映射了 **30080**。Docker 端口映射是白名单，没写进去的端口宿主机上根本没有监听，连接直接被拒。

`curl -s` 会把错误信息吞掉，所以看起来像"服务返回空"。加 `-w '%{http_code}'` 会看到 `000`（curl 自己的"连不上"码）。

绕过方法（不用重建集群）：

```bash
kubectl -n ingress-nginx port-forward svc/ingress-nginx-controller 8080:80 > /dev/null 2>&1 &
PF_PID=$!
sleep 4
curl -s -i localhost:8080/api/orders/O1001
curl -s localhost:8080/healthz ; echo
kill $PF_PID
```

`port-forward` 和 Docker 端口映射完全是两条路：它通过 **apiserver 建一条 SPDY/WebSocket 隧道**，把本地 8080 直接接到 controller Pod 的 80，不经过 Docker 网络层，所以**不受任何端口映射限制**。代价是只在 `kubectl` 进程活着期间有效。

---

## 16. Ingress：确认请求真的走了七层

`curl -i` 的响应头里**没有 `Server: nginx`**（新版 ingress-nginx 默认不再回显），所以别用这个头判断。真正的证据在 controller 的访问日志：

```bash
kubectl -n ingress-nginx logs deploy/ingress-nginx-controller --tail=10
```

```
127.0.0.1 - - [17/Dec/2026:05:49:29 +0000] "GET /api/orders/O1001 HTTP/1.1" 200 68 "-" "curl/8.7.1"
  93 0.044 [order-devops-order-service-80] [] 10.244.1.2:8080 68 0.045 200 6e2bf8e1...
```

| 字段 | 值 | 含义 |
|---|---|---|
| `[order-devops-order-service-80]` | namespace-service-port | 匹配到哪条规则 |
| `[]` | 空 | 没走重试 |
| `10.244.1.2:8080` | **Pod IP:容器端口** | 实际承接请求的上游 |
| `68` | 响应体字节 | 和 JSON 长度一致 |
| 末尾 `200` | 上游状态码 | Pod 返回的 |

日志里还有两条关键信息：

- `Found valid IngressClass ingressclass="nginx"` → class 匹配成功
- `updating Ingress status ... newValue=[{"hostname":"localhost"}]` → kind 版 controller 用 `--publish-status-address=localhost`，所以 `kubectl get ingress` 的 `ADDRESS` 显示 `localhost` 而不是空

**对比 `localhost:30080` 那条路径**：它是四层的，kube-proxy 按 IP:PORT 直接转发，中间没有任何东西理解 HTTP，所以既不能按 path 分流，也不会出现在 controller 日志里。**这两个端口的对比，就是「四层 vs 七层」最直白的教材。**

---

## 17. 一个不影响功能但会误导人的现象

`kubectl get pods` 里看到 `AGE 11h`，但集群是刚建的。

原因：kind 跑在 Docker Desktop 的 Linux VM 里，VM 从休眠唤醒后内部时钟还停在约 10 小时前，kubelet 就把错误的时间写进了 `creationTimestamp`。之后 NTP 追上真实时间，但**已写入的时间戳不会回头改**。

验证：

```bash
date ; docker exec devops-worker date        # 两边时间一致（CST vs UTC，差 8 小时时区）
kubectl -n order-devops get pod -o jsonpath='{range .items[*]}{.metadata.name}{"\t"}{.metadata.creationTimestamp}{"\n"}{end}'
```

会看到 `2026-12-16T17:27:47Z` 这种明显偏早的值。

**判断依据**：同一个集群里，早期对象 AGE 偏大 10 小时、后期对象（如 HPA）AGE 正常——**两个对象 AGE 差 10 小时本身就是证据**。

不影响任何功能（metrics 采集和 HPA 决策都用相对时间差，不依赖绝对时间戳），但看容器日志时间时要记得减 10 小时。

---

## 18. 本地做不了的，必须上真 TKE

| 考点 | 本地 kind | 真 TKE |
|---|---|---|
| `Service type=LoadBalancer` 自动建 CLB | 永远 `<pending>` | 自动创建，拿到真实 IP |
| `Global Router` / `VPC-CNI` 网络行为 | 用 kindnet | 真实 CNI 插件 |
| `L5/L20/L50` 集群规格 | 不存在 | 控制台选项 |
| 集群管理费与销毁流程 | 无 | 必须真做一遍 |
| 控制台界面（WebShell、监控大盘） | 无 | 有 |

所以云端那 1 小时的验收清单是：建集群 → 配 kubectl → `apply` 同一套清单（镜像换回 CNB 地址）→ 验证 Pod 与 NodePort → 跑一次滚动更新 → 建 Ingress 看 CLB 自动创建 → **删 Ingress 和 CLB** → 销毁集群六项核对。

详细步骤见 [stage3-tke.md](stage3-tke.md)。

---

## 19. 清理

```bash
kubectl -n order-devops delete deployment load     # 如果有
kind delete cluster --name devops
```

`kind delete` 会删掉三个节点容器、Docker 网络、kubeconfig 里的 context。**和 CVM 不同，这里没有"关机但系统盘继续计费"的隐藏项**，删干净就是删干净。

---

## 20. 实测数据汇总

| 项目 | 结果 |
|---|---|
| 集群创建耗时 | 约 40 秒 |
| 镜像构建（arm64 原生） | 12.4 秒（含缓存） |
| 镜像大小 | 压缩 6.08MB / 解压约 20MB |
| Pod 就绪耗时 | 6 秒（含 readinessProbe `initialDelay 2s`） |
| 空跑 CPU 基线 | 1%–17%（探针 + 采样抖动） |
| HPA 扩容峰值 | **244%**，3 → 6（公式算 9，被 max 截断） |
| HPA 缩容耗时 | 约 **8 分钟**（6→3） |
| 坏镜像发版 | 新 Pod `ErrImagePull`，旧 6 个全存活，curl 100% 通 |
| 自愈补 Pod | **1 秒** |
| 连续性测试 | 40 次请求全 200（低频，不代表无缺口） |
| 节点内存占用 | 3 节点合计约 2.5 GiB / Docker 上限 7.75 GiB |
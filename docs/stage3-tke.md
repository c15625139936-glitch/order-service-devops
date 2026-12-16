# 阶段三：TKE 容器编排

对应考纲模块：**容器与编排（31%）**，五个模块里占比最高。

---

## 一、预算与纪律（先看这个）

| 项 | 单价（广州） | 说明 |
|---|---|---|
| TKE 集群管理费 L5 | 0.13 元/小时 | 不足 1 小时按 1 小时 |
| CVM 标准型 S5 2核4G 按量 | 约 0.30 元/小时 | |
| 系统盘 50GB 高性能云硬盘 | 约 0.03 元/小时 | |
| 公网流量（拉镜像） | 约 0.8 元/GB | 拉 5.52 MB ≈ 0.005 元 |
| **合计** | **≈0.46 元/小时** | |

**整个阶段控制在 3 小时内，成本约 1.4 元。封顶 3 元。**

三条铁律：

1. **计时从点击"创建集群"开始。** 集群管理费从创建完成那一刻起算，不是从部署应用开始。所以创建前把要敲的命令先看一遍，别开着集群读文档。
2. **不用 LoadBalancer 类型的 Service。** 用 NodePort，省掉 0.2 元/小时的 CLB。
3. **做完立刻销毁，且要逐项核对。** 销毁 ≠ 关机。CVM 关机后系统盘和公网 IP 继续计费。

---

## 二、前置检查（创建集群前做）

### 2.1 确认镜像能拉

这一步如果跳过，后面会卡在 `ImagePullBackOff` 上，白烧集群时长。

在本地跑：

```bash
docker pull docker.cnb.cool/c15625139936-glitch/order-service-devops:latest
```

**能拉下来**：太好了，说明制品库公开可读，TKE 也能直接拉。

**报 `unauthorized` / `denied`**：制品库需要认证。执行下面这步，生成一个 Secret 备用（集群建好后 apply）：

```bash
kubectl create secret docker-registry cnb-registry \
  --docker-server=docker.cnb.cool \
  --docker-username=<CNB 的 Git Username> \
  --docker-password=<CNB 的访问令牌> \
  -n order-devops
```

然后在 `k8s/deployment.yaml` 的 `spec.template.spec` 下加两行：

```yaml
    spec:
      imagePullSecrets:
        - name: cnb-registry
      containers:
```

> Secret 不要写成 yaml 文件提交到仓库。`.gitignore` 里已经排除了 `k8s/**/*secret*.yaml`，就是为了防这个。用命令行创建，内容只存在于集群里。

### 2.2 确认账户余额

按量计费会**预冻结**费用。余额建议留 50 元以上，否则集群可能创建失败。

---

## 三、创建集群（约 8 分钟）

控制台路径：**容器服务 TKE → 集群 → 新建**

关键选项和选择理由：

| 选项 | 选什么 | 为什么 |
|---|---|---|
| 集群类型 | **标准集群** | Serverless 集群讲不了节点、NodePort、DaemonSet，砍掉半壁考点 |
| 集群规格 | **L5** | 最便宜的一档，0.13 元/小时，支持 5 个节点，够用 |
| 地域 | **广州** | 离你近，延迟低；价格与深圳金融区相同档位 |
| 集群网络 | 新建 VPC 或选已有 | 默认即可 |
| 容器网络插件 | **Global Router** | VPC-CNI 会占用子网 IP，实验用不需要；Global Router 更省心 |
| 节点计费模式 | **按量计费** | 包年包月退不掉 |
| 节点机型 | **标准型 S5，2核4G** | 最便宜的够用配置 |
| 节点数量 | **1** | 实验只需要一台 |
| 系统盘 | 50GB 高性能云硬盘 | 默认值 |
| 公网带宽 | **按流量计费** + 分配公网 IP | 拉 5.52MB 镜像几乎免费；**不分配公网 IP 会拉不到镜像** |

⚠️ **最后一条最重要**：节点没有公网出口，`docker.cnb.cool` 就访问不到，Pod 会永远卡在 `ImagePullBackOff`。

创建过程 5-10 分钟。**这期间也在计费**，别去干别的。

---

## 四、连接集群

两条路，选一条。

### 路径 A：控制台 WebShell（零配置，推荐）

集群列表 → 点进集群 → 右上角 **「登录」/「远程终端」** → 直接在浏览器里敲 kubectl。

优点：不用装 kubectl、不用配 kubeconfig、立刻可用。

### 路径 B：本地 kubectl

```bash
brew install kubectl
```

然后在集群详情页下载 kubeconfig，放到 `~/.kube/config`：

```bash
mkdir -p ~/.kube && mv ~/Downloads/cls-*.yaml ~/.kube/config
chmod 600 ~/.kube/config
kubectl get nodes
```

`chmod 600` 是因为 kubeconfig 里含集群管理员证书，权限放开等于把集群交给所有人。

**下面是所有命令都假设你已经在 WebShell 或本地 kubectl 环境里。**

---

## 五、部署（约 3 分钟）

### 5.1 拿到清单文件

如果集群里没有你的代码，用 `kubectl apply -f <URL>` 直接应用 GitHub 上的文件，或者把文件内容复制进 WebShell。

本地有仓库的话直接：

```bash
cd ~/Projects/order-service-devops
kubectl apply -f k8s/namespace.yaml
```

**为什么先单独 apply namespace？** 因为后面所有资源都声明了 `namespace: order-devops`，namespace 不存在时 apply 会报 `namespaces "order-devops" not found`。

### 5.2 依次应用其余资源

```bash
kubectl apply -f k8s/configmap.yaml
kubectl apply -f k8s/deployment.yaml
kubectl apply -f k8s/service.yaml
kubectl apply -f k8s/hpa.yaml
```

`kubectl apply` 的语义是「声明期望状态」。它对比文件里的配置和集群里的现状，只发差异。重复执行是安全的——这叫**幂等**，是声明式 API 的核心特性。对比 `kubectl create`，那个重复执行会报 AlreadyExists。

**先不要 apply ingress.yaml**，那是最后单独演示的，涉及花钱。

### 5.3 观察 Pod 起来

```bash
kubectl get pods -n order-devops -w
```

`-w` 是 watch，实时刷新。按 Ctrl+C 退出。

预期看到三个阶段：

```
NAME                             READY   STATUS              RESTARTS   AGE
order-service-7d8f9c6b5-xxxxx    0/1     ContainerCreating   0          5s
order-service-7d8f9c6b5-xxxxx    0/1     Running             0          12s
order-service-7d8f9c6b5-xxxxx    1/1     Running             0          15s
```

三个状态的含义，这是考点：

| 状态 | 含义 |
|---|---|
| `ContainerCreating` | 拉镜像、建网络、挂卷。这步慢通常是镜像大或网络差 |
| `Running 0/1` | 容器起来了，但 readinessProbe 还没通过，**不接流量** |
| `Running 1/1` | 就绪探针通过，加入 Service 后端 |

`READY 0/1` 那几秒正是 readinessProbe 在起作用。如果没配就绪探针，Pod 一 Running 就会被塞流量，这时服务可能还没准备好。

### 5.4 排查：卡在 ImagePullBackOff

```bash
kubectl describe pod <pod名> -n order-devops | tail -20
```

看 Events 那段的报错：

- `unauthorized` / `denied` → 回第二节，建 imagePullSecret
- `no such host` / `i/o timeout` → 节点没有公网出口，回第三节检查公网 IP
- `not found` → 镜像地址拼错，核对 `docker.cnb.cool/...:latest`

---

## 六、验证（这是考纲重点）

### 6.1 看 Pod 分布

```bash
kubectl get pods -n order-devops -o wide
```

`-o wide` 多显示两列：Pod IP 和所在节点。你会看到 3 个 Pod 都调度到同一台节点（因为只有一台），但各自的 Pod IP 不同。

### 6.2 从集群内部访问服务

最省事的办法是起一个临时 Pod 当客户端：

```bash
kubectl run curl-test --image=curlimages/curl:latest --rm -it --restart=Never -n order-devops -- sh
```

进去之后：

```sh
curl http://order-service/healthz
curl http://order-service/api/orders/O1001
curl http://order-service/metrics
exit
```

**关键理解**：这里用的是 Service 的名字 `order-service`，不是 IP。

DNS 解析链路是：Pod 的 `/etc/resolv.conf` 指向 CoreDNS → CoreDNS 把 `order-service` 解析成 `order-service.order-devops.svc.cluster.local` → 返回 Service 的 ClusterIP → kube-proxy 用 iptables/IPVS 规则把流量转发到后面某个 Pod。

**完整的 DNS 名是 `<service>.<namespace>.svc.cluster.local`**。跨 namespace 访问必须写全名，同 namespace 才能简写。

### 6.3 验证负载均衡

```bash
for i in 1 2 3 4 5 6; do
  kubectl run curl-$i --image=curlimages/curl:latest --rm -it --restart=Never \
    -n order-devops -- curl -s http://order-service/metrics | grep uptime
done
```

每个 Pod 的 `app_uptime_seconds` 不同，说明流量确实分散到了不同 Pod 上。

> 更严谨的做法是看 `app_requests_total` 的增长分布，但那需要多次采样，这里看 uptime 差异足够说明问题。

### 6.4 验证 Service 的后端列表

```bash
kubectl get endpoints order-service -n order-devops
```

应该列出 3 个 `IP:8080`。**这就是 Service 实现负载均衡的机制**：controller 根据 selector 匹配 Pod，把就绪的 Pod IP 写进 Endpoints 对象，kube-proxy 监听 Endpoints 变化更新转发规则。

如果某个 Pod 的就绪探针失败，它会**从 Endpoints 里被摘掉**——这是 readinessProbe 的真正作用，不是「标记不健康」，是「从流量池里移出」。

### 6.5 验证非 root

```bash
kubectl exec -it <pod名> -n order-devops -- id
```

预期 `uid=10001(appuser)`。这是阶段一 Dockerfile 和这一阶段 securityContext 双重保障的结果。

---

## 七、自愈实验（3 分钟，最直观的一课）

删掉一个 Pod，看控制器补回来。

```bash
kubectl get pods -n order-devops
kubectl delete pod <随便挑一个pod名> -n order-devops
kubectl get pods -n order-devops -w
```

**预期**：被删的 Pod 消失，几秒内出现一个新的（名字不同），总数回到 3。

原理链条：

```
Deployment（期望 3 个）
  → ReplicaSet（实际观测到 2 个）
    → 创建新 Pod
      → 调度器选节点
        → kubelet 拉镜像起容器
```

**这个链条叫「调谐循环」（reconcile loop）**，是 K8s 最核心的设计。你不告诉它"怎么做"，只告诉它"要什么样"，它自己想办法达到。

顺便验证一件事：**你删不掉 Pod**。删了立刻重建，只要 Deployment 还在。想让 Pod 真正消失，得改 Deployment 的 replicas 或者删 Deployment。

---

## 八、滚动更新与回滚（5 分钟，考纲必考）

### 8.1 做一次变更

改一下副本数，或者更真实一点——改镜像标签。

```bash
kubectl set image deployment/order-service \
  order-service=docker.cnb.cool/c15625139936-glitch/order-service-devops:latest \
  -n order-devops
```

因为标签没变，这次可能不触发。换个方式，直接改副本数：

```bash
kubectl scale deployment order-service --replicas=4 -n order-devops
```

或者改环境变量触发滚动：

```bash
kubectl set env deployment/order-service DEMO_VERSION=v2 -n order-devops
```

然后立刻观察：

```bash
kubectl rollout status deployment/order-service -n order-devops
kubectl get pods -n order-devops -w
```

**你会看到什么**：新旧 Pod 交替出现，**任何时刻可用 Pod 都不少于 3 个**。

这就是 `maxUnavailable: 0` + `maxSurge: 1` 的效果：先起 1 个新的（总数 4），等它就绪，再杀 1 个旧的（回到 3），循环推进。

### 8.2 回滚

```bash
kubectl rollout history deployment/order-service -n order-devops
```

会看到版本号列表。回退一步：

```bash
kubectl rollout undo deployment/order-service -n order-devops
```

**底层做了什么**：Deployment 保留着旧的 ReplicaSet（`revisionHistoryLimit: 5` 决定保留几个）。回滚就是把流量切回旧 ReplicaSet——不需要重新构建镜像，几秒钟完成。

这就是为什么镜像必须用**不可变标签**（commit sha）：回滚的前提是"版本 2 的镜像永远指向同一份代码"。如果用 `latest`，回滚回去可能拉到的是别的东西。

> 这条在面试里是高频问题：**「你们的镜像标签怎么定的？」** 答 `latest` 直接扣分，答 commit sha 或语义化版本 + 不可变仓库策略才有分。

### 8.3 验证滚动更新期间零中断

这个实验有点难做（需要持续压测 + 观察错误率），但可以用简单办法观察：

```bash
kubectl rollout restart deployment/order-service -n order-devops
kubectl get pods -n order-devops -w
```

盯住 `READY` 列，确认没有出现"所有 Pod 同时 0/1"的瞬间。这就是零中断的直观证据。

---

## 九、HPA 压测（5 分钟）

### 9.1 先确认 HPA 能读到指标

```bash
kubectl get hpa -n order-devops
```

预期：

```
NAME            REFERENCE                  TARGETS   MINPODS   MAXPODS   REPLICAS
order-service   Deployment/order-service   2%/50%    3         6         3
```

`TARGETS` 显示 `2%/50%` 说明 metrics-server 正常，当前 CPU 用量是 requests 的 2%。

**如果显示 `<unknown>/50%`**：metrics-server 没就绪，等 1-2 分钟再看。这是 TKE 自带组件，通常几分钟内可用。

### 9.2 制造压力

起一个死循环请求的 Pod：

```bash
kubectl run loadgen --image=busybox:1.36 --restart=Never -n order-devops -- \
  sh -c 'while true; do wget -q -O- http://order-service/healthz > /dev/null; done'
```

它会持续打 `/healthz`。

**但注意**：单线程的 wget 循环打不满 3 个 Pod 的 CPU。要更快见效，起 3 个：

```bash
for i in 1 2 3; do
  kubectl run loadgen-$i --image=busybox:1.36 --restart=Never -n order-devops -- \
    sh -c 'while true; do wget -q -O- http://order-service/healthz > /dev/null; done'
done
```

### 9.3 观察扩容

```bash
kubectl get hpa -n order-devops -w
```

盯 `REPLICAS` 列。预期几分钟内从 3 涨到 4、5、6。

如果一直不动，检查两件事：

1. `TARGETS` 里的百分比有没有超过 50
2. `kubectl describe hpa order-service -n order-devops` 看 Events 有没有 `failed to get cpu utilization`

**很可能你会看到百分比上不去**——因为这个 Go 服务太轻了，一个 `/healthz` 请求几乎不耗 CPU。这不是实验失败，而是真实结论：

> **HPA 对无状态、低计算密度的服务效果有限。** 它适合 CPU 密集型（图像处理、加解密）或者有明确 QPS 指标的场景。对这种「查内存 map」的服务，压到 CPU 50% 需要极高的 QPS。

如果实在触发不了，退一步验证机制本身：

```bash
kubectl patch hpa order-service -n order-devops \
  -p '{"spec":{"metrics":[{"type":"Resource","resource":{"name":"cpu","target":{"type":"Utilization","averageUtilization":1}}}]}}'
```

把阈值压到 1%，必然触发扩容。**观察它扩到 6 之后不再继续**（maxReplicas 生效），然后把阈值改回 50。

### 9.4 清理压测

```bash
kubectl delete pod -n order-devops --all -l run=loadgen
kubectl delete pod loadgen-1 loadgen-2 loadgen-3 -n order-devops --ignore-not-found
```

### 9.5 观察缩容的耐心

删掉压测后，**不要急**。`scaleDown.stabilizationWindowSeconds: 300` 意味着要等 5 分钟才缩。这正是防止抖动的设计。

想知道为什么需要这个窗口：如果没有它，流量高峰刚过去 Pod 就被杀，下一个高峰又得重建——扩容是秒级，但拉镜像起容器是分钟级，来回震荡比不扩缩还糟。

---

## 十、Ingress 演示（2 分钟，花 0.2 元）

**这一步可选。** 如果预算紧张或者时间不够，跳过它不影响其他考点。

```bash
kubectl apply -f k8s/ingress.yaml
```

等 1-2 分钟，CLB 创建需要时间：

```bash
kubectl get ingress -n order-devops
```

`ADDRESS` 列会出现一个 IP 或域名——那是自动创建的 CLB。

访问验证：

```bash
curl http://<那个IP>/healthz
curl http://<那个IP>/api/orders/O1001
```

**立即删除**：

```bash
kubectl delete -f k8s/ingress.yaml
```

然后**去 CLB 控制台确认实例消失**。这一步不能省，历史上很多人 Ingress 删了但 CLB 留着，一直扣钱。

记住 Ingress 和 Service 的分工：

| | 层级 | 干什么 |
|---|---|---|
| Service | 四层（TCP） | 给一组 Pod 一个固定入口 |
| Ingress | 七层（HTTP） | 按域名/路径把请求分给不同 Service |

---

## 十一、销毁（最重要的一节）

### 11.1 删除集群

TKE 控制台 → 集群 → 找到 `order-devops-cluster` → **销毁**

⚠️ 弹窗里会有「是否同时销毁节点」的选项，**必须勾选**。不勾选的话 CVM 会留下来，每台 0.3 元/小时继续扣。

### 11.2 六项逐一核对

| # | 去哪看 | 确认什么 |
|---|---|---|
| 1 | TKE → 集群 | 集群列表里没有它了 |
| 2 | CVM → 实例 | 没有残留实例；状态是"已销毁"而不是"已关机" |
| 3 | 云硬盘 CBS | 没有"未挂载"状态的盘 |
| 4 | 负载均衡 CLB | 实例列表为空 |
| 5 | 弹性公网 IP | 没有"未绑定"的 EIP |
| 6 | 费用中心 → 按量计费 | 次日没有新增扣费 |

**第 6 项是唯一可信的验证。** 前五项都是"看起来删了"，只有账单不说话。

### 11.3 如果忘了销毁

按 0.46 元/小时算：

| 放置时长 | 花费 |
|---|---|
| 1 天 | 11 元 |
| 1 周 | 77 元 |
| 1 个月 | 331 元 |

**比整个认证实验的预算还贵。** 所以建议：创建集群的同时设一个手机闹钟，2 小时后提醒。

---

## 十二、验收清单

- [ ] 集群创建成功，`kubectl get nodes` 显示 1 个 Ready 节点
- [ ] 3 个 Pod 全部 `Running 1/1`
- [ ] `kubectl get endpoints` 显示 3 个后端
- [ ] 集群内 `curl http://order-service/healthz` 返回 `ok`
- [ ] `kubectl exec ... -- id` 显示 `uid=10001`
- [ ] 删一个 Pod，确认自动补回
- [ ] 改副本数触发滚动更新，`kubectl get pods -w` 看到新旧交替
- [ ] `kubectl rollout history` 有多个版本，`undo` 能回退
- [ ] `kubectl get hpa` 显示 `TARGETS` 不是 `<unknown>`
- [ ] （可选）Ingress 验证路由后已删除
- [ ] **集群已销毁，六项核对完成，费用中心无新增**

---

## 十三、这一阶段的考点映射

| 考纲要点 | 本阶段的实物 |
|---|---|
| 集群管理 | L5 集群创建、网络插件选择、节点池 |
| 工作负载 | Deployment、ReplicaSet、Pod 三级关系 |
| 服务发现与负载均衡 | Service、Endpoints、CoreDNS |
| 配置管理 | ConfigMap、环境变量注入 |
| 健康检查 | readinessProbe vs livenessProbe |
| 滚动更新 | maxSurge / maxUnavailable / rollout undo |
| 弹性伸缩 | HPA v2、metrics-server、behavior 策略 |
| 七层路由 | Ingress、Ingress Controller、CLB |
| 安全 | securityContext、runAsNonRoot、imagePullSecret |

面试时最能讲的一段：**「滚动更新的 maxUnavailable 设为 0，意味着更新期间可用副本数不降；代价是需要额外一个 Pod 的配额。回滚靠的是保留历史 ReplicaSet，所以镜像标签必须不可变。」** 三句话把三个考点串起来了。
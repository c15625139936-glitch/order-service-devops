# ============================================================
# 生产用 Dockerfile：两阶段构建
#
# 第一阶段（builder）只负责把 Go 源码编译成二进制，
# 第二阶段（runtime）只装那个二进制，编译器和源码全部丢弃。
# 结果：镜像从约 900MB 降到约 15MB。
# ============================================================

# ---------- 阶段一：构建 ----------
# AS builder 给这个阶段起名，后面 COPY --from=builder 靠这个名字定位。
# alpine 版本基础镜像约 7MB，比 debian 版小一个数量级；
# 而且 Go 编译不依赖 glibc，用 alpine 完全够。
FROM golang:1.22-alpine AS builder

# 所有后续指令的工作目录，不存在会自动创建。
# 固定目录名便于缓存命中，不要用随机路径。
WORKDIR /src

# 关键设计：只 COPY 依赖清单和源码，不 COPY 整个上下文。
# Docker 按行计算层缓存，只要 go.mod 没变，这一层就复用，
# 后面的 go build 只在源码变更时才真正执行。
# 如果这里写成 COPY . .，那么改一个 README 也会让依赖层失效。
COPY go.mod main.go ./

# CGO_ENABLED=0 → 编译成纯静态二进制，不依赖目标系统的 libc，
#                  才能扔进 alpine 甚至 scratch 里跑。
# GOOS=linux    → 保证在 macOS/Windows 上构建出的也是 Linux 二进制，
#                  这一步很多人漏掉，本地 build 出来跑不了。
# -ldflags="-s -w" → 去掉符号表和调试信息，体积再减 30% 左右。
RUN CGO_ENABLED=0 GOOS=linux go build -ldflags="-s -w" -o /out/server .


# ---------- 阶段二：运行 ----------
# 全新起点，上一阶段的所有东西都没带过来，只带下面那一行 COPY。
FROM alpine:3.20

# 容器默认以 root 运行，一旦被拿下就是宿主机级风险。
# 创建一个无特权用户，后面用 USER 切换。
# -D 不设密码，-u 10001 固定 UID（固定 UID 才能和宿主机权限策略对齐）。
RUN adduser -D -u 10001 appuser

WORKDIR /app

# --from=builder 表示从上一个阶段取文件，而不是从构建上下文取。
# 这是多阶段构建的核心指令。
COPY --from=builder /out/server ./server

# 切换到非 root 用户。此后的所有进程都以 appuser 身份运行。
USER appuser

# 声明占用端口。注意这只是文档性声明，
# 真正的端口暴露由 docker run -p 或 K8s Service 决定。
EXPOSE 8080

# 容器健康检查。Docker 自己会按间隔探测，
# 连续失败三次把容器标记为 unhealthy。
# 它和 K8s 的 livenessProbe 是两套机制，后面会讲区别。
HEALTHCHECK --interval=10s --timeout=3s --start-period=5s --retries=3 \
  CMD wget -qO- http://127.0.0.1:8080/healthz || exit 1

# 用 exec 形式（JSON 数组），不要用 shell 形式。
# shell 形式会包一层 /bin/sh -c，PID 1 是 sh 而不是服务进程，
# 导致 SIGTERM 传不到服务，K8s 优雅退出会超时强杀。
CMD ["./server"]
# BENZHI_README

## 项目说明

- 项目：zhanglei10281852-gif/gogo-130
- 项目用途：一个用 Go 实现的林区巡护调度后端，覆盖巡护排班、任务派发、途中异常上报、 物资领用、记录回填与月度考核六项流程。服务为自包含的单一二进制，仅依赖 Go 标准库，默认监听 52640 端口。
- Go 工具链：`golang:1.26`
- 前端工具链：无

## 标准构建、运行和测试命令

进入容器后执行：

```bash
# 编译
cd '/app' && GOTOOLCHAIN=local go build ./...

# 启动
cd '/app' && GOTOOLCHAIN=local go run ./cmd/server

# 测试
cd '/app' && GOTOOLCHAIN=local go test ./...
```

## Docker 构建和进入容器

```bash
chmod +x build_benzhi_docker.sh
./build_benzhi_docker.sh benzhi-task-130-amd64 linux/amd64
./build_benzhi_docker.sh benzhi-task-130-arm64 linux/arm64
docker run -it benzhi-task-130-amd64:latest
docker run -it --platform linux/arm64 benzhi-task-130-arm64:latest
```

## 题目验证命令

1. 预期退出码 1：`go test -timeout=120s -count=1 -v ./internal/timeutil -run "^TestSolarNoonFollowsTheEquationOfTime$"`

## Bug 复现

Bug 现象、触发步骤和完整错误信息见 `BUG_REPRO.md`。

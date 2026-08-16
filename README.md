# 林区巡护调度服务 (Patrol Scheduler)

一个用 Go 实现的林区巡护调度后端，覆盖巡护排班、任务派发、途中异常上报、
物资领用、记录回填与月度考核六项流程。服务为自包含的单一二进制，仅依赖
Go 标准库，默认监听 **52640** 端口。

## 业务规则

- 巡护须 **两人以上** 组队，日出后出发、日落前归站（按站点经纬度计算日出日落）。
- 车辆与装备须 **提前一天** 预约、先到先得；火险任务可 **当日优先占用**。
- **高火险期**（每年 11 月至次年 5 月）路线须覆盖全部防火卡口与瞭望塔。
- 轨迹与照片须在归站后 **两小时内** 上传，超时自动提醒站长。
- 护林员月休假 **不少于四天**，排班冲突须报站长审批。
- 多名调度员并发编排时，同一车辆或人员只能被一个计划锁定；并发抢占保留最近一次保存并提示双方重新确认。
- 网络中断或终端故障导致未上传时，数据本地缓存，恢复后按原时间戳自动补传，不丢不重。

## 项目结构

```
cmd/server/         服务入口，加载配置、启动 HTTP 与后台恢复任务
internal/domain/    领域模型：巡护状态机、资源目录、考核规则
internal/store/     并发安全内存持久化、原子资源预约、上传缓存
internal/scheduler/ 应用编排：排班/派发/回填/恢复后台任务
internal/httpapi/   HTTP 接入层（标准库 ServeMux）
internal/timeutil/  NOAA 日出日落计算
config.json         站点与服务配置
```

生产包 6 个，生产 Go 文件 12 个，测试文件 6 个。

## 端口

默认 `:52640`，可在 `config.json` 的 `listen_addr` 修改。

## 主要接口

| 方法 | 路径 | 说明 |
|------|------|------|
| GET  | `/healthz` | 健康检查 |
| POST | `/api/patrols` | 创建巡护计划（草稿） |
| GET  | `/api/patrols` | 列出全部计划 |
| GET  | `/api/patrols/{id}` | 查询计划详情 |
| POST | `/api/patrols/{id}/reserve` | 锁定车辆/装备/人员（`{"approve":bool}`） |
| POST | `/api/patrols/{id}/dispatch` | 派发任务 |
| POST | `/api/patrols/{id}/depart` | 出发（进入途中） |
| POST | `/api/patrols/{id}/return` | 归站 |
| POST | `/api/patrols/{id}/records` | 上传轨迹/照片（失败返回 202 并缓存） |
| POST | `/api/patrols/{id}/anomalies` | 途中异常上报 |
| POST | `/api/patrols/{id}/archive` | 归档进入考核台账 |
| POST | `/api/patrols/{id}/cancel` | 取消并释放资源 |
| GET  | `/api/conflicts` | 并发冲突记录 |
| GET  | `/api/assessments/{station}/{year}/{month}` | 月度考核 |
| GET  | `/api/notifications` | 站长提醒（超时等） |
| POST | `/api/recovery/retry` | 手动触发缓存补传 |
| GET  | `/api/recovery/pending` | 查看待补传记录 |

### 创建巡护示例

```json
{
  "id": "P-20260616-01",
  "station_id": "ST-001",
  "ranger_ids": ["R-01", "R-02"],
  "vehicle_id": "V-01",
  "equipment_ids": ["E-LOC-1", "E-MED-1", "E-RAD-1"],
  "route_ids": ["RT-N"],
  "date": "2026-06-16",
  "depart_at": "2026-06-16T06:30:00+08:00",
  "return_at": "2026-06-16T18:00:00+08:00",
  "is_fire_risk": false,
  "created_by": "dispatcher-A"
}
```

## 本地启动

需要 Go 1.26 及以上版本，仅依赖标准库。

```bash
go run ./cmd/server -config config.json
```

服务启动后访问 `http://localhost:52640/healthz`。

## 测试

```bash
go test -timeout=120s -count=1 ./...
```

测试覆盖正常路径、错误路径、状态迁移、并发抢占与取消、以及网络中断后的失败恢复（缓存补传、原时间戳归档、幂等不重）。

## Docker

```bash
# 构建（支持 amd64 / arm64）
docker build -t patrol-scheduler:latest .

# 运行
docker run -p 52640:52640 patrol-scheduler:latest
```

多架构构建：

```bash
docker buildx build --platform linux/amd64,linux/arm64 -t patrol-scheduler:latest .
```

镜像为多阶段构建：构建阶段基于 `golang:1.26-bookworm`（与 `go.mod` 的 `go 1.26` 一致），最终镜像基于 `scratch`，仅包含运行二进制与配置，以非 root 用户运行并暴露 52640 端口。

## 状态流

```
draft -> reserved -> dispatched -> active -> returned -> reported -> archived
                                   |          |             |
                                   |          +-> overdue -->+ (超时提醒站长，补传后标记迟到)
                                   +-> cancelled (释放资源)
```

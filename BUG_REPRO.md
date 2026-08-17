# Bug Reproduction

## 包的性质

当前 test_model_fix 保存的是被测模型修复后的结果源码，不是初始含 Bug 源码。要复现原始缺陷，必须检出下面固定的 parent SHA；不要在当前修复结果源码上期待重新出现修复前失败。生成系统使用的可信验证补丁和完整验证日志仅在本地留存，不提交到结果分支。

## 问题现象

冬春两季排巡护老是被日照窗口挡住，夏天却一切正常。站点在东经 113.15、北纬 27.85，时区 +8。用 POST /api/patrols 排一条 2026-02-11 的火险期巡护，depart_at 写 07:15、return_at 写 18:10，返回 400，error 是 departure 2026-02-11 07:15:00 +0800 STATION is before sunrise 2026-02-11 07:38:09.41908636 +0800 STATION；可当地二月中旬天亮得比这早得多，查过的日出是 07:07 左右，07:15 出发本来是合法的，把 depart_at 改成 07:40 才收得下。反过来 11 月 3 日排一条 depart_at 06:45、return_at 17:30 的巡护也被拒，error 是 return 2026-11-03 17:30:00 +0800 STATION is not before sunset 2026-11-03 17:09:34.823411444 +0800 STATION，而当地十一月初的日落其实在 17:42 前后，17:30 归站完全来得及，改成 17:05 才排得进去。把服务算出来的两个时刻按月份摊开看，规律很整齐：1 月 15 日报 07:49:08 与 18:23:25，2 月 11 日报 07:38:09 与 18:45:45，4 月 15 日报 05:40:23 与 18:30:17，5 月 14 日报 05:04:54 与 18:35:26，7 月 26 日报 06:20:18 与 19:54:03，10 月 15 日报 06:08:16 与 17:39:08，11 月 3 日报 06:07:30 与 17:09:34，12 月 15 日报 07:01:56 与 17:25:13；而查得到的正确值是 1 月 15 日 07:19:39 与 17:53:56，2 月 11 日 07:07:49 与 18:15:25，4 月 15 日 06:02:28 与 18:52:22，5 月 14 日 05:38:29 与 19:09:01，7 月 26 日 05:47:05 与 19:20:50，10 月 15 日 06:27:43 与 17:58:35，11 月 3 日 06:39:52 与 17:41:56，12 月 15 日 07:10:53 与 17:34:11。每一天的日出与日落都朝同一个方向偏同样多分钟，昼长一分不差，偏的是整个白昼窗口在钟面上的位置：2 月 11 日整体晚了约 30 分钟，11 月 3 日整体早了约 32 分钟，7 月 26 日早了约 33 分钟，而 6 月下旬几乎看不出来，6 月 21 日报 05:32:08 与 19:26:31，正确值是 05:32:01 与 19:26:25，只差七秒。极地那一套判断也没问题，北纬 85 度的夏至仍然报不出日出日落。11 月到次年 5 月正是这个站的高火险期，日照窗口这条硬规则又只在这段时间被大量触发，所以调度员的感受是冬春排班要么被顶回来要么被逼成一个明显不合理的时间。先不要修改代码。请调查为什么日出日落的时刻会整体偏移，给出可核验证据、完整因果链，并定位具体 Go 文件和符号。

## 含 Bug 版本

- 仓库：zhanglei10281852-gif/gogo-130
- 仓库地址：https://github.com/zhanglei10281852-gif/gogo-130.git
- parent SHA：e649f5722c2f662623c660656335dda2e0ef0aa0

## 复现步骤

```bash
git clone -- https://github.com/zhanglei10281852-gif/gogo-130.git bug-repro
cd bug-repro
git checkout --detach e649f5722c2f662623c660656335dda2e0ef0aa0
go test -timeout=120s -count=1 -v ./internal/timeutil -run "^TestSolarNoonFollowsTheEquationOfTime$"
```

## 双架构完整错误信息

### linux/amd64

- 容器内复现预期退出码：1
- 容器内复现实际退出码：1

stdout：

```text
$ go test -timeout=120s -count=1 -v ./internal/timeutil -run "^TestSolarNoonFollowsTheEquationOfTime$"
=== RUN   TestSolarNoonFollowsTheEquationOfTime
    equation_of_time_test.go:59: 2026-01-15: solar noon at 786.3 minutes past midnight, want 756.8 (equation of time -9.4)
--- FAIL: TestSolarNoonFollowsTheEquationOfTime (0.00s)
FAIL
FAIL	github.com/forest/patrol-scheduler/internal/timeutil	0.002s
FAIL

```

stderr：

```text
(empty)
```

### linux/arm64

- 容器内复现预期退出码：1
- 容器内复现实际退出码：1

stdout：

```text
$ go test -timeout=120s -count=1 -v ./internal/timeutil -run "^TestSolarNoonFollowsTheEquationOfTime$"
=== RUN   TestSolarNoonFollowsTheEquationOfTime
    equation_of_time_test.go:59: 2026-01-15: solar noon at 786.3 minutes past midnight, want 756.8 (equation of time -9.4)
--- FAIL: TestSolarNoonFollowsTheEquationOfTime (0.01s)
FAIL
FAIL	github.com/forest/patrol-scheduler/internal/timeutil	0.126s
FAIL

```

stderr：

```text
(empty)
```

## 通过条件

定位 internal/timeutil/suntime.go 的 Compute 里计算时差方程辅助量的那一行 y := math.Pow(math.Tan(toRad(epsilon)), 2)，说明 NOAA 的时差方程用的是黄赤交角一半的正切的平方，也就是 toRad(epsilon/2)，这里少了除以二；说明数值后果可以直接算：黄赤交角约 23.44 度，tan 平方约 0.1879，而正确的一半约 11.72 度、tan 平方约 0.0431，辅助量被放大约 4.4 倍；说明时差方程里与这个辅助量成正比的项（主项是它乘 sin(2L0)，另有它的平方乘 sin(4L0) 与带偏心率的交叉项）因此一起放大，而只含偏心率的那一项减去 2e·sinM 不变，于是这条曲线的半年周期成分被放大、年周期成分不变，年摆幅从正确的约 −14.2 到 +16.5 分钟（约 31 分钟）变成约 −44.6 到 +48.9 分钟（约 93 分钟）；说明为什么日出与日落总是同向等量偏移而昼长不变：赤纬用的是 sin(epsilon) 乘 sin(appLong)，那里用整个黄赤交角是对的，所以赤纬、时角 h 与由此得到的昼长 8h 分钟都没有错，日出为 720 减 4 乘经度 减 eoT 减 4h、日落为 720 减 4 乘经度 减 eoT 加 4h，错的 eoT 只把两者一起平移，两者之差与极昼极夜判断都不受影响，北纬 85 度夏至仍然报不出日出日落；说明为什么 6 月下旬几乎看不出来：夏至前后太阳平黄经 L0 约 90 度，sin(2L0) 与 sin(4L0) 都接近 0，与辅助量成正比的整块贡献自己消失了，所以 6 月 21 日的偏差只有约 0.1 分钟（七秒），而偏差在 L0 约 45、135、225、315 度也就是 2 月上旬与 11 月上旬前后达到最大，实测 2 月 11 日约 −30.3 分钟、11 月 3 日约 +32.4 分钟；说明既有的三条 timeutil 测试为什么全过（TestSunriseBeforeSunsetSameDay 用 6 月 15 日只查日出早于日落且同一天，TestSunEventReasonableBounds 用 6 月 21 日只查日出小时落在 4 到 7、日落小时落在 17 到 20，TestPolarDayNoSunEvent 查极昼），以及为什么 scheduler 与 httpapi 的测试也全过（它们都调用同一个 Compute 反推出发与归站时刻，误差被一起带过去而抵消了）；说明业务后果与季节的对应关系：出发要晚于日出、归站要早于日落这条硬规则被 400 拒掉的正是冬春合法的排班，2 月 11 日 07:15 出发被判早于日出（实际日出 07:07:49）、11 月 3 日 17:30 归站被判晚于日落（实际日落 17:41:56），而 11 月到次年 5 月恰好是这个站的高火险期；说明正确行为是把辅助量改回用黄赤交角的一半，使 1 月 15 日回到 07:19:39 与 17:53:56、2 月 11 日回到 07:07:49 与 18:15:25、11 月 3 日回到 06:39:52 与 17:41:56、12 月 15 日回到 07:10:53 与 17:34:11，太阳正午绕着 12:27.4 这个无时差基准在约 31 分钟的幅度内摆动；有可核验证据且目标仓库零改动；本题的校准与远端复跑均在 golang:1.26-bookworm linux/amd64 单架构完成，结论可用同一环境复核。

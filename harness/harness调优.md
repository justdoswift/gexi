# Harness 调优记录
	
	## 2026-12-24 ZSFP-1300 排查出现单步卡顿 10 分 29 秒
	
	### 现象
	- 排查 ZSFP-1300（乐企接入授权使用单位联用类型回显 null）时，一个 codemode 步骤在界面上显示「思考中 · 10分29秒」，实际是一条命令跑到超时。
	- 该步骤原本只想查 dp-02-tax-api 的构建时间和 baseinfo 缓存名，这两项本身都很快；卡住的是同脚本里附加的 Redis 查询。
	
	### 直接原因
	脚本里写了一条无范围限制的 Redis 全库扫描：
	
	    redis-cli -h 192.168.7.134 -p 6379 -a <password> --scan --pattern '*7384797692526411796*'
	
	- --scan 没有 --count 限制，等于把整个 Redis 实例的 key 遍历一遍；该实例 key 量大，命令一直跑到 codemode 的 300 秒超时才被终止。
	- codemode 脚本是整段执行完才返回全部输出，前面的快速查询结果也被压在这个慢命令后面，整体表现为「思考中 10分29秒」。
	- 这条命令同时违反了排障纪律里「不要用 redis-cli --scan / KEYS 全库遍历」的规定。
	
	### 正确做法
	1. 先按缓存名 + 主键拼精确 key 直接读，例如：
	
	       redis-cli -h 192.168.7.134 -p 6379 -a <password> --no-auth-warning GET 'TAX_BASE_AGENCY::7384797692526411796'
	
	2. 确需扫描时加限制并单独跑：--count 100 + timeout 10，或只查已知前缀。
	3. 一个 codemode 脚本里不要混入可能很慢的命令；慢命令拆开或加超时，避免阻塞前面已完成的查询结果。
	4. 对需要等前置结果的排查，先返回已确认的代码/数据证据（本次是 ctest122305 在 12-24 11:00 被清空 relation_type/leqi_union_type，以及 PG baseinfo 构建早于 dp-13 发布），不要为补一个非必需的缓存查询把整步拖到超时。
	
	### Harness 层可改进点
	- 对 codemode 脚本内单条外部命令设置默认超时（如 30–60 秒）并在超时处明确报出是哪条命令，而不是让整个脚本等到全局超时才失败。
	- 脚本内多条命令时分段输出，先打印已完成部分的 stdout，避免一个慢命令导致前面的结果不可见。
	- 对 redis-cli --scan / KEYS 这类全库遍历命令在 harness 侧给出提示或限制（例如检测到无 --count 的 scan 时提醒改为精确 key 查询）。
	
## 2026-12-24 再次卡顿 4 分 57 秒：整目录递归 grep

### 现象
- 查 ZSFP-1301 的需求与接口文档时，codemode 步骤显示「正在运行 · 4分57秒」，一条命令等到 300 秒超时才被终止。

### 直接原因
- 在同一条命令里对多个大目录做了整目录递归搜索：

      grep -rln 'queryDrawerRegister' ~/Desktop ~/Documents ~/Downloads /Users/gepeng/gitlab

- 这些目录文件量很大（Documents、gitlab 源码与依赖目录），grep 一直扫到 codemode 全局超时。
- 和上一次 redis-cli --scan 同类：慢命令放进 codemode 脚本会把整步拖到超时。

### 正确做法
1. 已知路径优先直接读，不要对家目录/大仓库根目录递归 grep。
2. 找文件先用 Spotlight（mdfind，带 timeout），或按明确目录 ls/find -maxdepth。
3. 源码搜索限定 1-2 个仓库 + --include，排除 target/node_modules/dist/.git，并用 timeout 10 包住。
4. 同一脚本先做快命令并立刻打印结果，慢查询单独拆开。


package targets

import (
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const t3SQLiteRowSeparator = "\x1f"

// expandHomePath 将以 ~/ 开头的路径展开为当前用户主目录绝对路径。
func expandHomePath(p string) string {
	// Step 1: 仅在存在 ~/ 前缀时解析当前用户主目录并拼接路径。
	if p == "" || !strings.HasPrefix(p, "~/") {
		return p
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return p
	}
	return filepath.Join(home, p[2:])
}

// t3CodeProbeCache 缓存 T3 Code 的 SQLite/WAL/SHM 元数据与本地 TCP 存活状态，
// 在数据库文件未变化时完全跳过 sqlite3 子进程启动。
type t3CodeProbeCache struct {
	mu             sync.Mutex
	dbPath         string
	resolvedDBPath string
	addr           string
	tcpCooldown    time.Duration
	nowFn          func() time.Time
	queryFn        func(ctx context.Context, dbPath string) (StatusSnapshot, bool, bool) // (snap, ok, transientErr)
	tcpProbeFn     func(ctx context.Context, addr string, timeout time.Duration) bool

	lastTCPCheck time.Time
	lastTCPAlive bool

	hasDBStat    bool
	lastDBMod    time.Time
	lastDBSize   int64
	lastWALMod   time.Time
	lastWALSize  int64
	lastSHMMod   time.Time
	lastSHMSize  int64
	hasDBSnap    bool
	cachedDBSnap StatusSnapshot
}

// newT3CodeProbeCache 初始化 T3 Code 探针缓存并提前解析主目录路径。
func newT3CodeProbeCache(dbPath, addr string) *t3CodeProbeCache {
	// Step 1: 预解析 ~/ 路径并配置默认 TCP 冷却周期与探针函数。
	return &t3CodeProbeCache{
		dbPath:         dbPath,
		resolvedDBPath: expandHomePath(dbPath),
		addr:           addr,
		tcpCooldown:    5 * time.Second,
		nowFn:          time.Now,
		queryFn:        queryT3CodeSQLiteWithRetrySignal,
		tcpProbeFn:     probeTCPAlive,
	}
}

// isServerAlive 检测 T3 Code 本地服务端口是否存活（带冷却缓存）。
func (c *t3CodeProbeCache) isServerAlive(ctx context.Context) bool {
	return c.checkTCPCached(ctx, c.nowFn())
}

// probe 结合进程状态、本地 TCP 端口与 SQLite 数据库变更返回 T3 Code 实时状态。
func (c *t3CodeProbeCache) probe(ctx context.Context, running bool) (StatusSnapshot, bool) {
	// Step 1: 结合进程与本地端口判定是否在线，离线时跳过所有 SQLite I/O。
	now := c.nowFn()
	serverAlive := c.checkTCPCached(ctx, now)
	if !running && !serverAlive {
		return StatusSnapshot{
			TargetID:  "t3-code",
			Status:    StatusOffline,
			Source:    "process",
			UpdatedAt: now,
		}, true
	}
	// Step 2: 仅当数据库文件存在且变更时执行只读 SQLite 查询。
	resolved := c.resolvedDBPath
	if resolved == "" && c.dbPath != "" {
		resolved = expandHomePath(c.dbPath)
	}
	if resolved != "" {
		if snap, ok := c.queryDBIfChanged(ctx, resolved, now); ok {
			return snap, true
		}
	}
	// Step 3: 数据库无活跃记录时回退为空闲状态并附带本地端口提示。
	detail := ""
	if serverAlive {
		detail = "Local server " + c.addr
	}
	return StatusSnapshot{
		TargetID:  "t3-code",
		Status:    StatusIdle,
		Detail:    detail,
		Source:    "process",
		UpdatedAt: now,
	}, true
}

// checkTCPCached 在冷却窗口内复用 TCP 存活结果，避免高频本地拨号。
func (c *t3CodeProbeCache) checkTCPCached(ctx context.Context, now time.Time) bool {
	// Step 1: 检查冷却期内是否存在有效缓存。
	c.mu.Lock()
	if !c.lastTCPCheck.IsZero() && now.Sub(c.lastTCPCheck) < c.tcpCooldown {
		alive := c.lastTCPAlive
		c.mu.Unlock()
		return alive
	}
	c.mu.Unlock()
	// Step 2: 发起短超时 TCP 探测并更新缓存。
	alive := c.tcpProbeFn(ctx, c.addr, 250*time.Millisecond)
	c.mu.Lock()
	c.lastTCPCheck = now
	c.lastTCPAlive = alive
	c.mu.Unlock()
	return alive
}

// queryDBIfChanged 比对主库与 WAL/SHM 的修改时间和大小，仅在变化时执行 SQLite 查询。
func (c *t3CodeProbeCache) queryDBIfChanged(ctx context.Context, resolvedPath string, now time.Time) (StatusSnapshot, bool) {
	// Step 1: 读取主库以及可选的 -wal/-shm 元数据。
	dbInfo, err := os.Stat(resolvedPath)
	if err != nil {
		return StatusSnapshot{}, false
	}
	walMod, walSize := statModAndSize(resolvedPath + "-wal")
	shmMod, shmSize := statModAndSize(resolvedPath + "-shm")
	// Step 2: 若三组元数据均未变化则直接命中内存缓存。
	if snap, ok, hit := c.checkDBStatCache(dbInfo, walMod, walSize, shmMod, shmSize, now); hit {
		return snap, ok
	}
	// Step 3: 执行只读查询；遇瞬态锁冲突不写负缓存，等待下轮重试。
	snap, ok, transientErr := c.queryFn(ctx, resolvedPath)
	if transientErr {
		return StatusSnapshot{}, false
	}
	c.storeDBStatCache(dbInfo, walMod, walSize, shmMod, shmSize, snap, ok, now)
	return snap, ok
}

// statModAndSize 安全读取可选附属文件（如 -wal/-shm）的修改时间与体积。
func statModAndSize(path string) (time.Time, int64) {
	info, err := os.Stat(path)
	if err != nil {
		return time.Time{}, 0
	}
	return info.ModTime(), info.Size()
}

// checkDBStatCache 判断当前文件元数据是否命中缓存并返回缓存结果。
func (c *t3CodeProbeCache) checkDBStatCache(dbInfo os.FileInfo, walMod time.Time, walSize int64, shmMod time.Time, shmSize int64, now time.Time) (StatusSnapshot, bool, bool) {
	// Step 1: 在互斥锁保护下比对主库、WAL 与 SHM 的时间戳与大小。
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.hasDBStat ||
		!dbInfo.ModTime().Equal(c.lastDBMod) || dbInfo.Size() != c.lastDBSize ||
		!walMod.Equal(c.lastWALMod) || walSize != c.lastWALSize ||
		!shmMod.Equal(c.lastSHMMod) || shmSize != c.lastSHMSize {
		return StatusSnapshot{}, false, false
	}
	// Step 2: 命中缓存时刷新快照时间戳并返回。
	if c.hasDBSnap {
		snap := c.cachedDBSnap
		snap.UpdatedAt = now
		return snap, true, true
	}
	return StatusSnapshot{}, false, true
}

// storeDBStatCache 保存最新文件元数据与查询结果到缓存。
func (c *t3CodeProbeCache) storeDBStatCache(dbInfo os.FileInfo, walMod time.Time, walSize int64, shmMod time.Time, shmSize int64, snap StatusSnapshot, ok bool, now time.Time) {
	// Step 1: 更新文件指纹与缓存快照。
	c.mu.Lock()
	c.hasDBStat = true
	c.lastDBMod = dbInfo.ModTime()
	c.lastDBSize = dbInfo.Size()
	c.lastWALMod = walMod
	c.lastWALSize = walSize
	c.lastSHMMod = shmMod
	c.lastSHMSize = shmSize
	c.hasDBSnap = ok
	if ok {
		snap.UpdatedAt = now
		c.cachedDBSnap = snap
	}
	c.mu.Unlock()
}

// probeT3CodeStatus 构造临时探针缓存并执行单次 T3 Code 状态探测。
func probeT3CodeStatus(ctx context.Context, running bool, dbPath string, addr string) (StatusSnapshot, bool) {
	return newT3CodeProbeCache(dbPath, addr).probe(ctx, running)
}

// probeTCPAlive 检测指定本地 TCP 地址是否可连通。
func probeTCPAlive(ctx context.Context, addr string, timeout time.Duration) bool {
	// Step 1: 空地址直接视为不可达。
	if addr == "" {
		return false
	}
	// Step 2: 使用短超时拨号并在成功时立即关闭连接。
	d := net.Dialer{Timeout: timeout}
	conn, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

// queryT3CodeSQLite 执行只读 SQLite 查询并返回规范化状态快照。
func queryT3CodeSQLite(ctx context.Context, dbPath string) (StatusSnapshot, bool) {
	snap, ok, _ := queryT3CodeSQLiteWithRetrySignal(ctx, dbPath)
	return snap, ok
}

// queryT3CodeSQLiteWithRetrySignal 通过单次只读 sqlite3 调用同时读取待审批数与最新会话状态。
func queryT3CodeSQLiteWithRetrySignal(ctx context.Context, dbPath string) (StatusSnapshot, bool, bool) {
	// Step 1: 查找系统自带或 PATH 中的 sqlite3 可执行文件。
	sqliteBin, ok := findSQLiteBinary()
	if !ok {
		return StatusSnapshot{}, false, false
	}
	// Step 2: 执行单条合并只读 SQL 并区分瞬态锁冲突。
	line, transientErr, ok := runT3SQLiteQuery(ctx, sqliteBin, dbPath)
	if !ok {
		return StatusSnapshot{}, false, transientErr
	}
	// Step 3: 将查询结果行解析为标准 StatusSnapshot。
	snap, parsed := parseT3SQLiteRow(line)
	return snap, parsed, false
}

// findSQLiteBinary 优先定位 /usr/bin/sqlite3，不存在时回退 PATH 查找。
func findSQLiteBinary() (string, bool) {
	const sysBin = "/usr/bin/sqlite3"
	if _, err := os.Stat(sysBin); err == nil {
		return sysBin, true
	}
	found, err := exec.LookPath("sqlite3")
	return found, err == nil
}

// runT3SQLiteQuery 运行只读合并 SQL 查询并捕获瞬态锁定或超时信号。
func runT3SQLiteQuery(ctx context.Context, sqliteBin, dbPath string) (string, bool, bool) {
	// Step 1: 构造 1.2s 超时与 `--` 安全参数分隔符的只读查询命令。
	qCtx, cancel := context.WithTimeout(ctx, 1200*time.Millisecond)
	defer cancel()
	combinedSQL := `SELECT COALESCE((SELECT COUNT(*) FROM projection_pending_approvals), 0), COALESCE((SELECT status FROM projection_thread_sessions ORDER BY updated_at DESC LIMIT 1), ''), COALESCE((SELECT provider_name FROM projection_thread_sessions ORDER BY updated_at DESC LIMIT 1), '');`
	cmd := exec.CommandContext(qCtx, sqliteBin, "-readonly", "-separator", t3SQLiteRowSeparator, "--", dbPath, combinedSQL)
	var stdout, stderr limitedBuffer
	stdout.max = 4096
	stderr.max = 4096
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	// Step 2: 执行并识别 locked/busy/timeout 等瞬态错误。
	if err := cmd.Run(); err != nil {
		errMsg := strings.ToLower(stderr.String() + " " + err.Error())
		if qCtx.Err() != nil || strings.Contains(errMsg, "locked") || strings.Contains(errMsg, "busy") {
			return "", true, false
		}
		return "", false, false
	}
	line := strings.TrimSpace(stdout.String())
	return line, false, line != ""
}

// parseT3SQLiteRow 将 sqlite3 返回的单行三列字段映射为 T3 Code 状态快照。
func parseT3SQLiteRow(line string) (StatusSnapshot, bool) {
	// Step 1: 拆分待审批数、原始会话状态与模型提供方三列。
	parts := strings.SplitN(line, t3SQLiteRowSeparator, 3)
	if len(parts) < 3 {
		return StatusSnapshot{}, false
	}
	pendingCnt := strings.TrimSpace(parts[0])
	rawState := strings.ToLower(strings.TrimSpace(parts[1]))
	provider := strings.TrimSpace(parts[2])
	// Step 2: 只要存在待审批项则优先上报 waiting_approval。
	if pendingCnt != "" && pendingCnt != "0" {
		return StatusSnapshot{
			TargetID:  "t3-code",
			Status:    StatusWaitingApproval,
			Detail:    fmt.Sprintf("%s pending approval(s)", pendingCnt),
			Source:    "sqlite",
			UpdatedAt: time.Now(),
		}, true
	}
	if rawState == "" {
		return StatusSnapshot{}, false
	}
	// Step 3: 映射线程状态字符串到规范 AgentStatus。
	status := StatusIdle
	switch rawState {
	case "running", "working", "streaming", "busy", "in_progress":
		status = StatusRunning
	case "waiting_approval", "approval", "pending_approval":
		status = StatusWaitingApproval
	case "error", "failed":
		status = StatusError
	}
	return StatusSnapshot{
		TargetID:  "t3-code",
		Status:    status,
		Detail:    provider,
		Source:    "sqlite",
		UpdatedAt: time.Now(),
	}, true
}

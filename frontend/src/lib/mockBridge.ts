import {
  ACTION_BY_ID,
  getStatusMeta,
  type ActionID,
  type ActivityEntry,
  type AgentStatus,
  type ControlIndex,
  type CustomProfileInput,
  type GestureKind,
  type HardwareSettings,
  type KeymapPresetInfo,
  type LayerConfig,
  type PTTConfig,
  type RoutingMode,
  type SaveKeymapPresetRequest,
  type SelfCheckReport,
  type StudioState,
  type TargetSummary,
  type ThemeMode,
  type TransportMode,
  type WindowStyle,
} from "../types/studio";
import {
  CONTROL_NAMES,
  GESTURE_LABELS,
  RESERVED_BUILTIN_IDS,
  cloneStudioState,
  deterministicSlugFallback,
  makeActivityId,
  normalizeProfileSlug,
  type BridgeMode,
  type StudioBridge,
} from "./bridgeTypes";
import {
  BUILTIN_KEYMAP_PRESETS,
  createDefaultLayers,
  createInitialMockState,
  createPresetLayers,
} from "./mockData";
import { resolveLayerPreviews, resolveUsageStats } from "./studioHelpers";

// 独立预览与测试使用的内存态 MockBridge，保持无上限单调统计与后端语义一致
export class MockBridge implements StudioBridge {
  readonly mode: BridgeMode = "mock";
  private state: StudioState = createInitialMockState();
  private customPresets: Array<KeymapPresetInfo & { layers: LayerConfig[] }> = [];
  private readonly listeners = new Set<(state: StudioState) => void>();

  // 将内置 6 套预设与用户自定义预设合并刷新到快照目录
  private syncPresetCatalog(): void {
    const customInfos: KeymapPresetInfo[] = this.customPresets
      .slice()
      .sort((a, b) => a.id.localeCompare(b.id))
      .map(({ layers: _layers, ...info }) => info);
    this.state.keymapPresets = [...BUILTIN_KEYMAP_PRESETS, ...customInfos];
  }

  // 递增版本号、刷新按键预览并广播最新状态快照
  private emit(): StudioState {
    // Step 1: 更新修订号、时间戳与当前层按键预览
    this.state.revision = (this.state.revision ?? 0) + 1;
    this.state.updatedAt = new Date().toISOString();
    const layer = this.state.layers[this.state.activeLayer] ?? this.state.layers[0];
    const target = this.getTarget(this.state.activeTargetId);
    if (layer && target) {
      this.state.keyPreviews = resolveLayerPreviews(layer, target.status, this.state.ptt, this.state.pttActive);
    }

    // Step 2: 深拷贝并通知所有订阅监听器
    const snapshot = cloneStudioState(this.state);
    for (const listener of this.listeners) {
      listener(snapshot);
    }
    return snapshot;
  }

  // 记录单次已完成用户操作到无上限统计计数器（与 100 条活动日志解耦）
  private recordUsageCount(isVoice: boolean): void {
    // Step 1: 获取并确保当日统计结构与 24 小时数组就绪
    const now = new Date();
    const dayKey = `${now.getFullYear()}-${String(now.getMonth() + 1).padStart(2, "0")}-${String(now.getDate()).padStart(2, "0")}`;
    const stats = resolveUsageStats(this.state.usageStats);
    if (stats.todayDate && stats.todayDate !== dayKey) {
      stats.todayTaps = 0;
      stats.todayVoice = 0;
      stats.hourlyActivity = new Array<number>(24).fill(0);
    }

    // Step 2: 递增今日点按、语音计数、累计总数与当前小时柱
    stats.todayDate = dayKey;
    stats.todayTaps += 1;
    stats.totalActions += 1;
    if (isVoice) stats.todayVoice += 1;
    stats.hourlyActivity[now.getHours()] += 1;
    this.state.usageStats = stats;
  }

  // 向有界 100 条近期活动列表头部追加记录
  private pushActivity(entry: Omit<ActivityEntry, "id" | "timestamp">): void {
    const full: ActivityEntry = {
      ...entry,
      id: makeActivityId(),
      timestamp: new Date().toISOString(),
    };
    this.state.activities = [full, ...this.state.activities].slice(0, 100);
  }

  // 根据目标 ID 安全解析目标摘要，缺失时回退至当前激活目标
  private getTarget(targetId: string): TargetSummary {
    return (
      this.state.targets.find((t) => t.id === targetId) ??
      this.state.targets.find((t) => t.id === this.state.activeTargetId) ??
      this.state.targets[0]
    );
  }

  // 将智能确认/取消等动作按当前目标状态解析为具体执行语义
  private resolveAction(target: TargetSummary, actionId: ActionID): { resolved: ActionID; note: string } {
    // Step 1: 智能确认在待审批态批准操作，其余态发送消息
    if (actionId === "smart_confirm") {
      if (target.status === "waiting_approval") {
        target.status = "running";
        target.statusDetail = "已批准待确认操作，继续执行";
        return { resolved: "approve", note: `智能确认 -> 批准 ${target.name} 权限请求` };
      }
      return { resolved: "send", note: `智能确认 -> 发送消息到 ${target.name}` };
    }

    // Step 2: 智能取消按审批中/运行中/空闲分别执行拒绝/停止/取消
    if (actionId === "smart_cancel") {
      if (target.status === "waiting_approval") {
        target.status = "idle";
        target.statusDetail = "已拒绝当前待确认操作";
        return { resolved: "reject", note: `智能取消 -> 拒绝 ${target.name} 请求` };
      }
      if (target.status === "running") {
        target.status = "idle";
        target.statusDetail = "已中断当前生成";
        return { resolved: "stop", note: `智能取消 -> 停止 ${target.name} 生成` };
      }
      return { resolved: "stop", note: `智能取消 -> 取消 ${target.name} 当前操作` };
    }

    // Step 3: 普通动作直接返回对应中文说明
    return {
      resolved: actionId,
      note: `已在 ${target.name} 执行「${ACTION_BY_ID[actionId]?.label ?? actionId}」`,
    };
  }

  // 解析控件与手势绑定的目标动作及覆盖应用 ID
  private resolveControlBinding(
    layer: LayerConfig,
    control: ControlIndex,
    gesture: GestureKind
  ): { actionId: ActionID; targetOverride?: string } | null {
    // Step 1: 解析 K1~K3 物理按键的短按、双击与长按绑定
    if (control === 0 || control === 1 || control === 2) {
      const slot = layer.keys[control];
      if (gesture === "double_press") {
        if (!slot.double || slot.double === "none") return null;
        return { actionId: slot.double, targetOverride: slot.doubleTarget || slot.targetOverride };
      }
      return {
        actionId: gesture === "long_press" ? slot.long : slot.short,
        targetOverride: slot.targetOverride,
      };
    }

    // Step 2: 解析旋钮按下、双击、长按与顺/逆时针旋转绑定
    if (control === 3) {
      if (gesture === "double_press") {
        if (!layer.knob.doublePress || layer.knob.doublePress === "none") return null;
        return { actionId: layer.knob.doublePress };
      }
      return { actionId: gesture === "long_press" ? layer.knob.longPress : layer.knob.press };
    }
    return { actionId: control === 4 ? layer.knob.cw : layer.knob.ccw };
  }

  // 处理切层、切换跟随模式、轮换目标等元动作（返回 null 表示需继续分发到目标应用）
  private async handleMetaAction(
    actionId: ActionID,
    control: ControlIndex,
    gesture: GestureKind
  ): Promise<StudioState | null> {
    // Step 1: 处理功能层顺/逆向切换
    if (actionId === "next_layer" || actionId === "prev_layer") {
      const delta = actionId === "next_layer" ? 1 : -1;
      const len = this.state.layers.length;
      this.state.activeLayer = (this.state.activeLayer + delta + len) % len;
      const nextLayer = this.state.layers[this.state.activeLayer];
      const activeTarget = this.getTarget(this.state.activeTargetId);
      this.recordUsageCount(false);
      this.pushActivity({
        source: "simulator",
        control: CONTROL_NAMES[control],
        gesture: GESTURE_LABELS[gesture],
        layerIndex: this.state.activeLayer,
        targetId: activeTarget.id,
        targetName: activeTarget.name,
        actionId,
        actionLabel: `切换到 ${nextLayer.name}`,
        ok: true,
        message: nextLayer.subtitle,
      });
      return this.emit();
    }

    // Step 2: 处理跟随模式切换与目标顺/逆向轮换
    if (actionId === "toggle_follow_mode") {
      this.recordUsageCount(false);
      return this.setRoutingMode(this.state.routingMode === "auto_follow" ? "locked" : "auto_follow");
    }

    if (actionId === "cycle_target" || actionId === "prev_target") {
      const enabled = this.state.targets.filter((t) => t.enabled !== false);
      const pool = enabled.length > 0 ? enabled : this.state.targets;
      const idx = Math.max(0, pool.findIndex((t) => t.id === this.state.activeTargetId));
      const delta = actionId === "cycle_target" ? 1 : -1;
      const nextTarget = pool[(idx + delta + pool.length) % pool.length];
      this.recordUsageCount(false);
      return this.setLockedTarget(nextTarget.id);
    }

    return null;
  }

  // 获取当前状态快照
  async getState(): Promise<StudioState> {
    return cloneStudioState(this.state);
  }

  // 切换明暗主题
  async setTheme(theme: ThemeMode): Promise<StudioState> {
    this.state.theme = theme;
    return this.emit();
  }

  // 切换窗口材质样式
  async setWindowStyle(style: WindowStyle): Promise<StudioState> {
    this.state.windowStyle = style;
    return this.emit();
  }

  // 切换关闭窗口时是否隐藏程序坞图标
  async setHideDockOnClose(hide: boolean): Promise<StudioState> {
    this.state.hideDockOnClose = hide;
    return this.emit();
  }

  // 切换应用内减少动效偏好
  async setReducedMotion(enabled: boolean): Promise<StudioState> {
    this.state.reducedMotion = enabled;
    return this.emit();
  }

  // 切换切层系统提示浮层开关
  async setShowHud(enabled: boolean): Promise<StudioState> {
    this.state.showHud = enabled;
    return this.emit();
  }

  // 关闭首次引导就绪卡片
  async dismissOnboarding(): Promise<StudioState> {
    this.state.onboardingDismissed = true;
    return this.emit();
  }

  // 恢复指定功能层为当前方案或出厂默认键位
  async resetLayer(layerIndex: number): Promise<StudioState> {
    // Step 1: 按当前所属预设（自定义时回退经典默认方案）恢复目标层键位
    const presetId =
      this.state.keymapPreset && this.state.keymapPreset !== "custom"
        ? this.state.keymapPreset
        : "classic_three_layer";
    const customHit = this.customPresets.find((p) => p.id === presetId);
    const defaults = customHit ? customHit.layers : createPresetLayers(presetId);
    if (layerIndex >= 0 && layerIndex < defaults.length && layerIndex < this.state.layers.length) {
      this.state.layers[layerIndex] = JSON.parse(JSON.stringify(defaults[layerIndex])) as LayerConfig;
    } else {
      const fallback = createDefaultLayers();
      if (layerIndex >= 0 && layerIndex < fallback.length && layerIndex < this.state.layers.length) {
        this.state.layers[layerIndex] = fallback[layerIndex];
      }
    }
    return this.emit();
  }

  // 一键应用内置或自定义键位预设方案并钳位当前活动层索引
  async applyKeymapPreset(presetId: string): Promise<StudioState> {
    // Step 1: 在内置与自定义预设中查找目标方案并深拷贝图层
    const builtinMeta = BUILTIN_KEYMAP_PRESETS.find((p) => p.id === presetId);
    const customMeta = this.customPresets.find((p) => p.id === presetId);
    const meta = builtinMeta ?? customMeta;
    if (!meta) {
      throw new Error(`未知键位预设方案: ${presetId}`);
    }
    const nextLayers = customMeta
      ? (JSON.parse(JSON.stringify(customMeta.layers)) as LayerConfig[])
      : createPresetLayers(presetId);
    this.state.layers = nextLayers;
    this.state.keymapPreset = presetId;
    if (this.state.activeLayer >= nextLayers.length) {
      this.state.activeLayer = Math.max(0, nextLayers.length - 1);
    }

    // Step 2: 写入预设切换活动记录并广播最新状态快照
    const target = this.getTarget(this.state.activeTargetId);
    this.pushActivity({
      source: "ui",
      control: "键位方案",
      gesture: "切换预设",
      layerIndex: this.state.activeLayer,
      targetId: target.id,
      targetName: target.name,
      actionId: "custom",
      actionLabel: `已应用键位方案：${meta.name}`,
      ok: true,
      message: meta.summary,
    });
    return this.emit();
  }

  // 创建或更新内存态用户自定义键位预设方案
  async saveCustomKeymapPreset(req: SaveKeymapPresetRequest): Promise<StudioState> {
    // Step 1: 校验方案名称并派生非碰撞安全 ID
    const name = req.name.trim();
    if (!name) throw new Error("请输入方案名称");
    const rawId = req.id?.trim() || normalizeProfileSlug(name) || deterministicSlugFallback(name);
    if (BUILTIN_KEYMAP_PRESETS.some((p) => p.id === rawId) || rawId === "custom" || rawId === "current") {
      throw new Error(`不能覆盖内置预设 ID: ${rawId}`);
    }
    const existing = this.customPresets.find((p) => p.id === rawId);
    const sourceLayers =
      req.layers && req.layers.length > 0
        ? req.layers
        : existing
          ? existing.layers
          : this.state.layers;
    const layers = JSON.parse(JSON.stringify(sourceLayers)) as LayerConfig[];

    // Step 2: 写入自定义预设集合并刷新目录与当前激活标识
    const record: KeymapPresetInfo & { layers: LayerConfig[] } = {
      id: rawId,
      name,
      description: req.description?.trim() || `${layers.length} 档自定义键位方案`,
      summary: req.description?.trim() || `${layers.length} 档自定义键位方案`,
      category: "custom",
      builtin: false,
      layerCount: layers.length,
      layers,
    };
    const existingIdx = this.customPresets.findIndex((p) => p.id === rawId);
    if (existingIdx >= 0) this.customPresets[existingIdx] = record;
    else this.customPresets.push(record);
    this.syncPresetCatalog();
    this.state.keymapPreset = rawId;
    return this.emit();
  }

  // 删除内存态用户自定义键位预设方案（禁止删除内置预设）
  async deleteCustomKeymapPreset(presetId: string): Promise<StudioState> {
    // Step 1: 拒绝内置预设并从自定义列表移除
    if (BUILTIN_KEYMAP_PRESETS.some((p) => p.id === presetId)) {
      throw new Error("不能删除内置键位预设");
    }
    this.customPresets = this.customPresets.filter((p) => p.id !== presetId);
    this.syncPresetCatalog();
    if (this.state.keymapPreset === presetId) {
      this.state.keymapPreset = "custom";
    }
    return this.emit();
  }

  // 导出内置、自定义或当前实时键位预设为版本化 JSON 字符串
  async exportKeymapPreset(presetId: string): Promise<string> {
    // Step 1: 解析待导出的目标预设元数据与图层列表
    const builtin = BUILTIN_KEYMAP_PRESETS.find((p) => p.id === presetId);
    const custom = this.customPresets.find((p) => p.id === presetId);
    const preset =
      presetId === "current"
        ? { id: "current", name: "当前键位配置", description: "从当前状态导出", layers: this.state.layers }
        : builtin
          ? { ...builtin, layers: createPresetLayers(builtin.id) }
          : custom;
    if (!preset) throw new Error(`未找到键位预设: ${presetId}`);

    // Step 2: 序列化为 keymote.keymap-preset/v1 规范 JSON
    return JSON.stringify(
      {
        schema: "keymote.keymap-preset/v1",
        version: 1,
        exportedAt: new Date().toISOString(),
        preset,
      },
      null,
      2
    );
  }

  // 解析并导入外部键位预设 JSON，冲突 ID 自动追加后缀，可选立即启用
  async importKeymapPreset(rawJson: string, applyNow: boolean): Promise<StudioState> {
    // Step 1: 解析兼容封装包或裸 Preset 结构的 JSON 文本
    const parsed = JSON.parse(rawJson) as {
      preset?: { id?: string; name?: string; description?: string; layers?: LayerConfig[] };
      id?: string;
      name?: string;
      description?: string;
      layers?: LayerConfig[];
    };
    const item = parsed.preset ?? parsed;
    if (!item.name?.trim() || !Array.isArray(item.layers) || item.layers.length === 0) {
      throw new Error("键位方案 JSON 缺少名称或有效按键层");
    }

    // Step 2: 对碰撞 ID 自动追加数字后缀并落盘，按需立即应用
    const base = normalizeProfileSlug(item.id || item.name) || deterministicSlugFallback(item.name);
    let candidate = BUILTIN_KEYMAP_PRESETS.some((p) => p.id === base) ? `${base}-custom` : base;
    let suffix = 2;
    while (this.customPresets.some((p) => p.id === candidate)) {
      candidate = `${base}-${suffix++}`;
    }
    await this.saveCustomKeymapPreset({
      id: candidate,
      name: item.name,
      description: item.description,
      layers: item.layers,
    });
    if (applyNow) {
      return this.applyKeymapPreset(candidate);
    }
    return this.emit();
  }

  // 执行模拟系统自检并返回延迟与检查项报告
  async runSelfCheck(): Promise<SelfCheckReport> {
    // Step 1: 汇总辅助功能、豆包输入法、状态服务与设备连接检查结果
    return {
      checkedAt: new Date().toISOString(),
      frontmostLatencyUs: 42,
      runningLatencyUs: 180,
      items: [
        {
          id: "accessibility",
          label: "辅助功能权限",
          status: this.state.permissions.accessibility ? "pass" : "warn",
          detail: this.state.permissions.accessibility ? "已授权，可发送快捷键与豆包右 Option" : "尚未授权",
        },
        {
          id: "doubao_ime",
          label: "豆包语音输入法",
          status: "pass",
          detail: "已检测到 com.bytedance.inputmethod.doubaoime.pinyin",
        },
        {
          id: "hook_server",
          label: "状态同步服务",
          status: this.state.hookServerRunning ? "pass" : "warn",
          detail: this.state.hookServerUrl,
        },
        {
          id: "au05_device",
          label: "AU05 硬件连接",
          status: this.state.device.connected ? "pass" : "warn",
          detail: this.state.device.connectionHint || "已就绪",
        },
      ],
    };
  }

  // 导出完整便携 JSON 配置包
  async exportConfig(): Promise<string> {
    // Step 1: 提取全部自定义应用配置
    const customProfiles = this.state.targets
      .filter((t) => t.kind === "custom")
      .map((t) => ({
        id: t.id,
        name: t.name,
        accentColor: t.accentColor,
        match: { bundleIds: t.bundleIds, processNames: t.processNames },
        actions: t.actions,
      }));

    // Step 2: 序列化完整 ConfigBundle JSON 文本
    return JSON.stringify(
      {
        version: 1,
        exportedAt: new Date().toISOString(),
        config: {
          version: 1,
          theme: this.state.theme,
          windowStyle: this.state.windowStyle,
          hideDockOnClose: this.state.hideDockOnClose,
          reducedMotion: this.state.reducedMotion,
          showHud: this.state.showHud,
          onboardingDismissed: this.state.onboardingDismissed,
          routingMode: this.state.routingMode,
          autoJumpOnKey: this.state.autoJumpOnKey,
          activeLayer: this.state.activeLayer,
          ptt: this.state.ptt,
          layers: this.state.layers,
        },
        profiles: customProfiles,
      },
      null,
      2
    );
  }

  // 解析并应用导入的便携 JSON 配置包
  async importConfig(rawJson: string): Promise<StudioState> {
    // Step 1: 解析 JSON 并回填核心偏好、路由与按键层配置
    const parsed = JSON.parse(rawJson) as {
      config?: Partial<StudioState>;
      profiles?: Array<{
        id?: string;
        name: string;
        accentColor?: string;
        match?: { bundleIds?: string[]; processNames?: string[] };
        bundleIds?: string[];
        processNames?: string[];
        actions?: TargetSummary["actions"];
      }>;
    } & Partial<StudioState>;

    const cfg = parsed.config ?? parsed;
    if (cfg.theme) this.state.theme = cfg.theme;
    if (cfg.windowStyle) this.state.windowStyle = cfg.windowStyle;
    if (typeof cfg.hideDockOnClose === "boolean") this.state.hideDockOnClose = cfg.hideDockOnClose;
    if (typeof cfg.reducedMotion === "boolean") this.state.reducedMotion = cfg.reducedMotion;
    if (typeof cfg.showHud === "boolean") this.state.showHud = cfg.showHud;
    if (typeof cfg.onboardingDismissed === "boolean") this.state.onboardingDismissed = cfg.onboardingDismissed;
    if (cfg.routingMode) this.state.routingMode = cfg.routingMode;
    if (typeof cfg.autoJumpOnKey === "boolean") this.state.autoJumpOnKey = cfg.autoJumpOnKey;
    if (typeof cfg.activeLayer === "number") this.state.activeLayer = cfg.activeLayer;
    if (cfg.ptt) this.state.ptt = cfg.ptt;
    if (Array.isArray(cfg.layers) && cfg.layers.length > 0) this.state.layers = cfg.layers;

    // Step 2: 重建导入包内的自定义应用配置
    if (Array.isArray(parsed.profiles)) {
      this.state.targets = this.state.targets.filter((t) => t.kind === "builtin");
      for (const p of parsed.profiles) {
        if (!p.name) continue;
        await this.saveCustomProfile({
          id: p.id,
          name: p.name,
          accentColor: p.accentColor || "#324e78",
          bundleIds: p.match?.bundleIds ?? p.bundleIds ?? [],
          processNames: p.match?.processNames ?? p.processNames ?? [p.name],
          actions: p.actions ?? {},
        });
      }
    }
    return this.emit();
  }

  // 切换自动跟随与锁定路由模式
  async setRoutingMode(mode: RoutingMode): Promise<StudioState> {
    // Step 1: 更新路由状态并记录中文活动日志
    this.state.routingMode = mode;
    const target = this.getTarget(this.state.activeTargetId);
    this.pushActivity({
      source: "ui",
      control: "路由模式",
      gesture: mode === "auto_follow" ? "自动跟随" : "锁定目标",
      layerIndex: this.state.activeLayer,
      targetId: target.id,
      targetName: target.name,
      actionId: "toggle_follow_mode",
      actionLabel: mode === "auto_follow" ? "切换为自动跟随前景应用" : `锁定目标: ${target.name}`,
      ok: true,
      message: mode === "auto_follow" ? "将根据当前前景 AI 应用自动切换" : `已锁定到 ${target.name}`,
    });
    return this.emit();
  }

  // 切换按键时是否自动跳转到目标 AI 应用
  async setAutoJumpOnKey(enabled: boolean): Promise<StudioState> {
    this.state.autoJumpOnKey = enabled;
    return this.emit();
  }

  // 启用或停用单个 AI 应用，并在停用当前目标时安全回退
  async setTargetEnabled(targetId: string, enabled: boolean): Promise<StudioState> {
    // Step 1: 更新目标生效开关
    const target = this.state.targets.find((t) => t.id === targetId);
    if (!target) return this.emit();
    target.enabled = enabled;

    // Step 2: 若停用的是当前激活目标，则自动切回首个已启用目标
    if (!enabled && this.state.activeTargetId === target.id) {
      const fallback =
        this.state.targets.find((t) => t.enabled && t.running) ??
        this.state.targets.find((t) => t.enabled);
      if (fallback) {
        this.state.activeTargetId = fallback.id;
      }
      if (this.state.routingMode === "locked") {
        this.state.routingMode = "auto_follow";
      }
    }
    return this.emit();
  }

  // 为指定应用设置或恢复单条自定义动作快捷键
  async setTargetActionShortcut(
    targetId: string,
    actionId: ActionID,
    keys: string[]
  ): Promise<StudioState> {
    // Step 1: 规范化按键数组并读取已覆盖集合
    const target = this.state.targets.find((t) => t.id === targetId);
    if (!target) return this.emit();
    const cleaned = keys.map((k) => k.trim().toLowerCase()).filter(Boolean);
    const overridden = new Set(target.overriddenActions ?? []);

    // Step 2: 空数组恢复默认，非空数组写入覆盖快捷键
    if (cleaned.length === 0) {
      overridden.delete(actionId);
      const defaults = createInitialMockState().targets.find((t) => t.id === targetId);
      if (defaults?.actions[actionId]) {
        target.actions[actionId] = defaults.actions[actionId];
      } else {
        delete target.actions[actionId];
      }
    } else {
      target.actions[actionId] = { type: "shortcut", keys: cleaned };
      overridden.add(actionId);
    }
    target.overriddenActions = Array.from(overridden);
    return this.emit();
  }

  // 批量恢复指定应用的全部自定义快捷键为出厂默认值
  async resetTargetShortcuts(targetId: string): Promise<StudioState> {
    // Step 1: 还原该目标的内置默认动作映射并清空覆盖标记
    const target = this.state.targets.find((t) => t.id === targetId);
    if (!target) return this.emit();
    const defaults = createInitialMockState().targets.find((t) => t.id === targetId);
    if (defaults) {
      target.actions = JSON.parse(JSON.stringify(defaults.actions));
    }
    target.overriddenActions = [];
    return this.emit();
  }

  // 仅在应用内锁定控制目标，不拉起外部窗口
  async setLockedTarget(targetId: string): Promise<StudioState> {
    // Step 1: 切换锁定目标并记录路由活动
    const target = this.getTarget(targetId);
    this.state.activeTargetId = target.id;
    this.state.routingMode = "locked";
    this.pushActivity({
      source: "ui",
      control: "路由模式",
      gesture: "锁定",
      layerIndex: this.state.activeLayer,
      targetId: target.id,
      targetName: target.name,
      actionId: "lock_target",
      actionLabel: `锁定目标: ${target.name}`,
      ok: true,
      message: `已锁定控制目标到 ${target.name}`,
    });
    return this.emit();
  }

  // 显式激活目标应用窗口并可选锁定路由
  async setActiveTarget(targetId: string, lock = false): Promise<StudioState> {
    // Step 1: 激活目标状态并按需切入锁定模式
    const target = this.getTarget(targetId);
    this.state.activeTargetId = target.id;
    if (lock) {
      this.state.routingMode = "locked";
    }
    target.running = true;
    if (target.status === "offline") {
      target.status = "idle";
      target.statusDetail = "已激活窗口";
    }

    // Step 2: 记录聚焦事件并广播快照
    this.pushActivity({
      source: "ui",
      control: "目标选择",
      gesture: lock ? "锁定" : "聚焦",
      layerIndex: this.state.activeLayer,
      targetId: target.id,
      targetName: target.name,
      actionId: "focus",
      actionLabel: lock ? `锁定目标: ${target.name}` : `聚焦 ${target.name}`,
      ok: true,
      message: `当前控制目标已切换为 ${target.name}`,
    });
    return this.emit();
  }

  // 切换当前激活按键层
  async setActiveLayer(layerIndex: number): Promise<StudioState> {
    const len = this.state.layers.length;
    this.state.activeLayer = ((layerIndex % len) + len) % len;
    return this.emit();
  }

  // 更新单层按键与旋钮映射
  async updateLayer(layer: LayerConfig): Promise<StudioState> {
    const idx = this.state.layers.findIndex((item) => item.index === layer.index);
    if (idx >= 0) {
      this.state.layers[idx] = JSON.parse(JSON.stringify(layer)) as LayerConfig;
      this.state.keymapPreset = "custom";
    }
    return this.emit();
  }

  // 触发模拟物理控件手势并更新无上限使用统计
  async triggerControl(control: ControlIndex, gesture: GestureKind): Promise<StudioState> {
    // Step 1: 查找当前层的控件绑定，空绑定直接返回
    const layer = this.state.layers[this.state.activeLayer] ?? this.state.layers[0];
    const binding = this.resolveControlBinding(layer, control, gesture);
    if (!binding) return this.emit();

    // Step 2: 优先处理切层/路由/目标轮换等元动作
    const metaResult = await this.handleMetaAction(binding.actionId, control, gesture);
    if (metaResult) return metaResult;

    // Step 3: 解析具体目标动作、递增单调统计并写入活动日志
    const target = this.getTarget(binding.targetOverride || this.state.activeTargetId);
    const { resolved, note } = this.resolveAction(target, binding.actionId);
    const isVoice = resolved === "push_to_talk" || resolved === "voice_toggle" || resolved === "dictation";
    this.recordUsageCount(isVoice);
    this.pushActivity({
      source: "simulator",
      control: CONTROL_NAMES[control],
      gesture: GESTURE_LABELS[gesture],
      layerIndex: this.state.activeLayer,
      targetId: target.id,
      targetName: target.name,
      actionId: resolved,
      actionLabel: ACTION_BY_ID[resolved]?.label ?? resolved,
      ok: true,
      message: note,
    });
    return this.emit();
  }

  // 模拟按住/松开按键（用于豆包按住说话实机测试，仅在 ptt_stop 计一次统计）
  async simulateKeyHold(control: ControlIndex, down: boolean): Promise<StudioState> {
    // Step 1: 更新按住状态与 PTT 录音标记
    this.state.pttActive = down;
    this.state.device.pressedControls = down ? [control] : [];
    const target = this.getTarget(this.state.activeTargetId);

    // Step 2: 仅在松开完成时递增一次语音统计，避免开始+结束重复双计
    if (!down) {
      this.recordUsageCount(true);
    }
    this.pushActivity({
      source: "simulator",
      control: CONTROL_NAMES[control],
      gesture: down ? "ptt_start" : "ptt_stop",
      layerIndex: this.state.activeLayer,
      targetId: target.id,
      targetName: target.name,
      actionId: "push_to_talk",
      actionLabel: down ? "按住说话开始" : "按住说话结束",
      ok: true,
      message: down ? "按住说话开始 (right_opt)" : "按住说话结束 (right_opt · 820ms)",
    });
    return this.emit();
  }

  // 更新豆包按住说话配置
  async updatePTTConfig(ptt: PTTConfig): Promise<StudioState> {
    this.state.ptt = JSON.parse(JSON.stringify(ptt)) as PTTConfig;
    return this.emit();
  }

  // 对指定目标直接执行单条动作测试
  async executeAction(targetId: string, actionId: ActionID): Promise<StudioState> {
    // Step 1: 解析目标动作、递增单调统计并记录测试活动
    const target = this.getTarget(targetId);
    const { resolved, note } = this.resolveAction(target, actionId);
    const isVoice = resolved === "push_to_talk" || resolved === "voice_toggle" || resolved === "dictation";
    this.recordUsageCount(isVoice);
    this.pushActivity({
      source: "ui",
      control: "快捷测试",
      gesture: "点击",
      layerIndex: this.state.activeLayer,
      targetId: target.id,
      targetName: target.name,
      actionId: resolved,
      actionLabel: ACTION_BY_ID[resolved]?.label ?? resolved,
      ok: true,
      message: note,
    });
    return this.emit();
  }

  // 注入模拟 Agent 状态变更事件（不计入用户按键统计）
  async simulateStatus(targetId: string, status: AgentStatus, detail?: string): Promise<StudioState> {
    // Step 1: 更新目标状态、运行标记及 Hook 最近事件时间
    const target = this.getTarget(targetId);
    const meta = getStatusMeta(status);
    target.status = status;
    target.running = status !== "offline";
    target.statusSource = "hook";
    target.statusDetail = detail || `模拟状态: ${meta.label}`;
    target.updatedAt = new Date().toISOString();

    const hook = this.state.hooks.find((h) => h.targetId === target.id);
    if (hook) hook.lastEventAt = target.updatedAt;

    // Step 2: 写入 Hook 状态变更活动并广播
    this.pushActivity({
      source: "hook",
      control: "Hook",
      gesture: status,
      layerIndex: this.state.activeLayer,
      targetId: target.id,
      targetName: target.name,
      actionId: "custom",
      actionLabel: `状态变更 -> ${meta.label}`,
      ok: status !== "error",
      message: target.statusDetail,
    });
    return this.emit();
  }

  // 创建或更新用户自定义 AI 应用配置
  async saveCustomProfile(profile: CustomProfileInput): Promise<StudioState> {
    // Step 1: 推导唯一安全的 slug ID 并校验内置保留 ID
    const explicitId = profile.id?.trim() || "";
    let slug =
      normalizeProfileSlug(explicitId || profile.name.trim()) ||
      normalizeProfileSlug(profile.bundleIds[0] ?? "") ||
      deterministicSlugFallback(profile.name.trim() || String(Date.now()));
    if (RESERVED_BUILTIN_IDS.has(slug)) {
      if (explicitId) {
        throw new Error(`不能覆盖内置应用 ID: ${slug}`);
      }
      slug = `custom-${slug}`;
    }

    // Step 2: 组装 TargetSummary 并写入或覆盖目标列表
    const existingIdx = this.state.targets.findIndex((t) => t.id === slug);
    const now = new Date().toISOString();
    const record: TargetSummary = {
      id: slug,
      name: profile.name.trim(),
      kind: "custom",
      accentColor: profile.accentColor || "#324e78",
      bundleIds: profile.bundleIds.filter(Boolean),
      processNames: profile.processNames.filter(Boolean),
      enabled: existingIdx >= 0 ? this.state.targets[existingIdx].enabled : true,
      running: false,
      status: "idle",
      statusDetail: "自定义应用配置已就绪",
      statusSource: "custom",
      updatedAt: now,
      capabilities: { hooks: true, localApi: false, builtinDictation: false, nativeApprove: false, customEditable: true },
      actions: profile.actions,
    };
    if (existingIdx >= 0) this.state.targets[existingIdx] = record;
    else this.state.targets.push(record);

    // Step 3: 记录新增/更新活动日志并广播
    this.pushActivity({
      source: "ui",
      control: "目标扩展",
      gesture: existingIdx >= 0 ? "更新" : "新增",
      layerIndex: this.state.activeLayer,
      targetId: record.id,
      targetName: record.name,
      actionId: "custom",
      actionLabel: existingIdx >= 0 ? `已更新配置 ${record.name}` : `已添加应用 ${record.name}`,
      ok: true,
      message: `Bundle ID: ${record.bundleIds.join(", ") || "按进程名匹配"}`,
    });
    return this.emit();
  }

  // 删除自定义 AI 应用配置
  async deleteCustomProfile(targetId: string): Promise<StudioState> {
    this.state.targets = this.state.targets.filter((t) => !(t.id === targetId && t.kind === "custom"));
    if (this.state.activeTargetId === targetId && this.state.targets.length > 0) {
      this.state.activeTargetId = this.state.targets[0].id;
    }
    return this.emit();
  }

  // 一键安装指定应用的状态同步 Hook
  async installHook(targetId: string): Promise<StudioState> {
    // Step 1: 标记 Hook 已安装并记录活动日志
    const hook = this.state.hooks.find((h) => h.targetId === targetId);
    if (hook) {
      hook.installed = true;
      hook.lastEventAt = new Date().toISOString();
      this.pushActivity({
        source: "ui",
        control: "Hook 安装器",
        gesture: "一键配置",
        layerIndex: this.state.activeLayer,
        targetId: hook.targetId,
        targetName: hook.name,
        actionId: "custom",
        actionLabel: `已安装 ${hook.name} Hook`,
        ok: true,
        message: `已写入 ${hook.configPath}`,
      });
    }
    return this.emit();
  }

  // 卸载指定应用的状态同步 Hook
  async uninstallHook(targetId: string): Promise<StudioState> {
    // Step 1: 标记 Hook 未安装并记录移除活动
    const hook = this.state.hooks.find((h) => h.targetId === targetId);
    if (hook) {
      hook.installed = false;
      this.pushActivity({
        source: "ui",
        control: "Hook 安装器",
        gesture: "卸载",
        layerIndex: this.state.activeLayer,
        targetId: hook.targetId,
        targetName: hook.name,
        actionId: "custom",
        actionLabel: `已移除 ${hook.name} Hook`,
        ok: true,
        message: `已从 ${hook.configPath} 清理配置`,
      });
    }
    return this.emit();
  }

  // 仅清空近期活动日志，保留持久化使用统计计数器不受影响
  async clearActivities(): Promise<StudioState> {
    this.state.activities = [];
    return this.emit();
  }

  // 显式归零使用统计计数器
  async resetUsageStats(): Promise<StudioState> {
    // Step 1: 生成当日日期键并将所有统计计数器与 24 小时数组清零
    const now = new Date();
    const dayKey = `${now.getFullYear()}-${String(now.getMonth() + 1).padStart(2, "0")}-${String(now.getDate()).padStart(2, "0")}`;
    this.state.usageStats = {
      todayDate: dayKey,
      todayTaps: 0,
      todayVoice: 0,
      totalActions: 0,
      hourlyActivity: new Array<number>(24).fill(0),
    };
    return this.emit();
  }

  // 模拟请求并授予辅助功能权限
  async requestAccessibility(): Promise<StudioState> {
    this.state.permissions.accessibility = true;
    this.state.permissions.details = "辅助功能与输入监控权限均已就绪，全部按键、滚轮与窗口控制可用。";
    return this.emit();
  }

  // 在独立浏览器模拟模式下空实现打开系统设置
  async openSystemSettings(_pane: "accessibility" | "input_monitoring"): Promise<void> {
    // 独立模拟模式无 macOS 系统设置面板
  }

  // 切换 AU05 传输模式
  async setTransportMode(mode: TransportMode): Promise<StudioState> {
    this.state.device.transportMode = mode;
    this.state.device.connected = true;
    this.state.device.bodyOnline = true;
    this.state.device.serialNumber = mode === "virtual" ? "AU05-SIM-2026" : "AU05-HID-0210";
    return this.emit();
  }

  // 更新设备硬件与手势参数
  async updateHardwareSettings(settings: HardwareSettings): Promise<StudioState> {
    this.state.device.settings = {
      ...this.state.device.settings,
      ...settings,
      micNoiseReduction: Math.max(0, Math.min(2, settings.micNoiseReduction)),
    };
    return this.emit();
  }

  // 重新连接模拟设备
  async reconnectDevice(): Promise<StudioState> {
    this.state.device.connected = true;
    this.state.device.bodyOnline = true;
    return this.emit();
  }

  // 安全断开模拟设备
  async safeDisconnect(): Promise<StudioState> {
    this.state.device.connected = false;
    this.state.device.bodyOnline = false;
    return this.emit();
  }

  // 注册状态快照更新监听并返回取消订阅函数
  onStateUpdated(handler: (state: StudioState) => void): () => void {
    this.listeners.add(handler);
    return () => {
      this.listeners.delete(handler);
    };
  }
}

import type {
  ActionID,
  AgentStatus,
  ControlIndex,
  CustomProfileInput,
  GestureKind,
  HardwareSettings,
  LayerConfig,
  PTTConfig,
  RoutingMode,
  SaveKeymapPresetRequest,
  SelfCheckReport,
  StudioState,
  ThemeMode,
  TransportMode,
  WindowStyle,
} from "../types/studio";

export type BridgeMode = "mygo" | "http" | "mock";

export interface StudioBridge {
  readonly mode: BridgeMode;
  getState(): Promise<StudioState>;
  setTheme(theme: ThemeMode): Promise<StudioState>;
  setWindowStyle(style: WindowStyle): Promise<StudioState>;
  setHideDockOnClose(hide: boolean): Promise<StudioState>;
  setReducedMotion(enabled: boolean): Promise<StudioState>;
  setShowHud(enabled: boolean): Promise<StudioState>;
  dismissOnboarding(): Promise<StudioState>;
  setRoutingMode(mode: RoutingMode): Promise<StudioState>;
  setAutoJumpOnKey(enabled: boolean): Promise<StudioState>;
  setTargetEnabled(targetId: string, enabled: boolean): Promise<StudioState>;
  setTargetActionShortcut(targetId: string, actionId: ActionID, keys: string[]): Promise<StudioState>;
  resetTargetShortcuts(targetId: string): Promise<StudioState>;
  setLockedTarget(targetId: string): Promise<StudioState>;
  setActiveTarget(targetId: string, lock?: boolean): Promise<StudioState>;
  setActiveLayer(layerIndex: number): Promise<StudioState>;
  applyKeymapPreset(presetId: string): Promise<StudioState>;
  saveCustomKeymapPreset(req: SaveKeymapPresetRequest): Promise<StudioState>;
  deleteCustomKeymapPreset(presetId: string): Promise<StudioState>;
  exportKeymapPreset(presetId: string): Promise<string>;
  importKeymapPreset(rawJson: string, applyNow: boolean): Promise<StudioState>;
  resetLayer(layerIndex: number): Promise<StudioState>;
  updateLayer(layer: LayerConfig): Promise<StudioState>;
  triggerControl(control: ControlIndex, gesture: GestureKind): Promise<StudioState>;
  simulateKeyHold(control: ControlIndex, down: boolean): Promise<StudioState>;
  updatePTTConfig(ptt: PTTConfig): Promise<StudioState>;
  executeAction(targetId: string, actionId: ActionID): Promise<StudioState>;
  simulateStatus(targetId: string, status: AgentStatus, detail?: string): Promise<StudioState>;
  saveCustomProfile(profile: CustomProfileInput): Promise<StudioState>;
  deleteCustomProfile(targetId: string): Promise<StudioState>;
  installHook(targetId: string): Promise<StudioState>;
  uninstallHook(targetId: string): Promise<StudioState>;
  clearActivities(): Promise<StudioState>;
  resetUsageStats(): Promise<StudioState>;
  runSelfCheck(): Promise<SelfCheckReport>;
  exportConfig(): Promise<string>;
  importConfig(rawJson: string): Promise<StudioState>;
  requestAccessibility(): Promise<StudioState>;
  openSystemSettings(pane: "accessibility" | "input_monitoring"): Promise<void>;
  setTransportMode(mode: TransportMode): Promise<StudioState>;
  updateHardwareSettings(settings: HardwareSettings): Promise<StudioState>;
  reconnectDevice(): Promise<StudioState>;
  safeDisconnect(): Promise<StudioState>;
  onStateUpdated(handler: (state: StudioState) => void): () => void;
}

export const CONTROL_NAMES: Record<ControlIndex, string> = {
  0: "Key 1",
  1: "Key 2",
  2: "Key 3",
  3: "Knob Press",
  4: "Knob CW",
  5: "Knob CCW",
};

export const GESTURE_LABELS: Record<GestureKind, string> = {
  short_press: "短按",
  double_press: "双击",
  long_press: "长按",
  rotate_cw: "顺时针旋转",
  rotate_ccw: "逆时针旋转",
};

export const RESERVED_BUILTIN_IDS = new Set([
  "antigravity",
  "codex",
  "workbuddy",
  "claude-desktop",
  "t3-code",
  "claude-code",
  "cursor",
  "windsurf",
  "zed",
  "opencode",
]);

// 深拷贝 StudioState 快照以隔离外部修改
export function cloneStudioState(state: StudioState): StudioState {
  return JSON.parse(JSON.stringify(state)) as StudioState;
}

// 生成单调唯一的模拟活动记录 ID
export function makeActivityId(): string {
  return `act-${Date.now()}-${Math.random().toString(36).slice(2, 7)}`;
}

// 规范化自定义应用 ID slug（仅保留小写字母、数字、下划线与连字符）
export function normalizeProfileSlug(raw: string): string {
  // Step 1: 逐字符过滤并将分隔符折叠为单个连字符
  const s = raw.trim().toLowerCase();
  let out = "";
  let prevDash = false;
  for (const ch of s) {
    if ((ch >= "a" && ch <= "z") || (ch >= "0" && ch <= "9") || ch === "_") {
      out += ch;
      prevDash = false;
    } else if (ch === "-" || ch === " " || ch === "." || ch === "/") {
      if (out.length > 0 && !prevDash) {
        out += "-";
        prevDash = true;
      }
    }
  }
  // Step 2: 裁剪首尾连字符并限制最大长度
  return out.replace(/^-+|-+$/g, "").slice(0, 64);
}

// 为非 ASCII 名称生成稳定的 FNV-1a 自定义 ID 回退值
export function deterministicSlugFallback(seed: string): string {
  // Step 1: 计算 32 位 FNV-1a 哈希并格式化为 8 位十六进制 ID
  let hash = 2166136261;
  for (let i = 0; i < seed.length; i++) {
    hash ^= seed.charCodeAt(i);
    hash = Math.imul(hash, 16777619);
  }
  return `custom-${(hash >>> 0).toString(16).padStart(8, "0")}`;
}

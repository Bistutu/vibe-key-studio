import { isMyGo } from "mygo-runtime";
import {
  StudioService,
  events,
  type CustomProfileInput as GeneratedCustomProfileInput,
  type LayerView as GeneratedLayerView,
  type SaveKeymapPresetRequest as GeneratedSaveKeymapPresetRequest,
} from "../mygo";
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
import type { BridgeMode, StudioBridge } from "./bridgeTypes";
import { MockBridge } from "./mockBridge";

export type { BridgeMode, StudioBridge } from "./bridgeTypes";

const httpBaseUrl = (import.meta.env.VITE_BRIDGE_HTTP_URL as string | undefined)?.replace(/\/+$/, "");
const httpBridgeToken = (import.meta.env.VITE_BRIDGE_HTTP_TOKEN as string | undefined)?.trim() || "";

// 原生 macOS WKWebView 运行时桥接层，直接调用 MyGo 强类型 Go RPC
class MyGoBridge implements StudioBridge {
  readonly mode: BridgeMode = "mygo";

  // 获取最新全量状态快照
  async getState(): Promise<StudioState> {
    return (await StudioService.getSnapshot()) as unknown as StudioState;
  }

  // 更新应用主题模式
  async setTheme(theme: ThemeMode): Promise<StudioState> {
    return (await StudioService.setTheme(theme)) as unknown as StudioState;
  }

  // 更新窗口材质样式
  async setWindowStyle(style: WindowStyle): Promise<StudioState> {
    return (await StudioService.setWindowStyle(style)) as unknown as StudioState;
  }

  // 更新关闭窗口隐藏程序坞开关
  async setHideDockOnClose(hide: boolean): Promise<StudioState> {
    return (await StudioService.setHideDockOnClose(hide)) as unknown as StudioState;
  }

  // 更新减少动效偏好
  async setReducedMotion(enabled: boolean): Promise<StudioState> {
    return (await StudioService.setReducedMotion(enabled)) as unknown as StudioState;
  }

  // 更新切层浮层提示开关
  async setShowHud(enabled: boolean): Promise<StudioState> {
    return (await StudioService.setShowHUD(enabled)) as unknown as StudioState;
  }

  // 关闭首次引导卡片
  async dismissOnboarding(): Promise<StudioState> {
    return (await StudioService.dismissOnboarding()) as unknown as StudioState;
  }

  // 恢复指定层默认键位
  async resetLayer(layerIndex: number): Promise<StudioState> {
    return (await StudioService.resetLayer(layerIndex)) as unknown as StudioState;
  }

  // 运行一键系统自检
  async runSelfCheck(): Promise<SelfCheckReport> {
    return (await StudioService.runSelfCheck()) as unknown as SelfCheckReport;
  }

  // 导出便携 JSON 配置
  async exportConfig(): Promise<string> {
    return await StudioService.exportConfig();
  }

  // 导入并应用 JSON 配置包
  async importConfig(rawJson: string): Promise<StudioState> {
    return (await StudioService.importConfig(rawJson)) as unknown as StudioState;
  }

  // 切换自动跟随与锁定模式
  async setRoutingMode(mode: RoutingMode): Promise<StudioState> {
    return (await StudioService.setRoutingMode(mode)) as unknown as StudioState;
  }

  // 切换按键自动跳转目标应用开关
  async setAutoJumpOnKey(enabled: boolean): Promise<StudioState> {
    return (await StudioService.setAutoJumpOnKey(enabled)) as unknown as StudioState;
  }

  // 开关单个 AI 应用生效状态
  async setTargetEnabled(targetId: string, enabled: boolean): Promise<StudioState> {
    return (await StudioService.setTargetEnabled(targetId, enabled)) as unknown as StudioState;
  }

  // 设置或恢复单条目标应用自定义快捷键
  async setTargetActionShortcut(
    targetId: string,
    actionId: ActionID,
    keys: string[]
  ): Promise<StudioState> {
    return (await StudioService.setTargetActionShortcut(targetId, actionId, keys)) as unknown as StudioState;
  }

  // 批量恢复目标应用默认快捷键
  async resetTargetShortcuts(targetId: string): Promise<StudioState> {
    return (await StudioService.resetTargetShortcuts(targetId)) as unknown as StudioState;
  }

  // 仅在应用内锁定目标应用（不激活外部窗口）
  async setLockedTarget(targetId: string): Promise<StudioState> {
    return (await StudioService.setLockedTarget(targetId)) as unknown as StudioState;
  }

  // 显式激活目标应用窗口并可选锁定
  async setActiveTarget(targetId: string, lock = false): Promise<StudioState> {
    return (await StudioService.focusTarget(targetId, lock)) as unknown as StudioState;
  }

  // 切换当前按键层
  async setActiveLayer(layerIndex: number): Promise<StudioState> {
    return (await StudioService.setLayer(layerIndex)) as unknown as StudioState;
  }

  // 一键切换并应用内置或自定义键位预设方案
  async applyKeymapPreset(presetId: string): Promise<StudioState> {
    return (await StudioService.applyKeymapPreset(presetId)) as unknown as StudioState;
  }

  // 创建或更新用户自定义键位预设方案
  async saveCustomKeymapPreset(req: SaveKeymapPresetRequest): Promise<StudioState> {
    return (await StudioService.saveCustomKeymapPreset(
      req as unknown as GeneratedSaveKeymapPresetRequest
    )) as unknown as StudioState;
  }

  // 删除用户自定义键位预设方案
  async deleteCustomKeymapPreset(presetId: string): Promise<StudioState> {
    return (await StudioService.deleteCustomKeymapPreset(presetId)) as unknown as StudioState;
  }

  // 导出内置、自定义或当前实时键位预设 JSON
  async exportKeymapPreset(presetId: string): Promise<string> {
    return await StudioService.exportKeymapPresetJSON(presetId);
  }

  // 导入外部键位预设 JSON 并可选立即应用
  async importKeymapPreset(rawJson: string, applyNow: boolean): Promise<StudioState> {
    return (await StudioService.importKeymapPresetJSON(rawJson, applyNow)) as unknown as StudioState;
  }

  // 保存单层按键与旋钮配置
  async updateLayer(layer: LayerConfig): Promise<StudioState> {
    return (await StudioService.updateLayerKeymap(
      layer as unknown as GeneratedLayerView
    )) as unknown as StudioState;
  }

  // 触发单次模拟控件手势
  async triggerControl(control: ControlIndex, gesture: GestureKind): Promise<StudioState> {
    return (await StudioService.simulateInput(control, gesture)) as unknown as StudioState;
  }

  // 触发模拟按住/松开按键（用于豆包 PTT 测试）
  async simulateKeyHold(control: ControlIndex, down: boolean): Promise<StudioState> {
    return (await StudioService.simulateKeyHold(control, down)) as unknown as StudioState;
  }

  // 更新豆包按住说话参数
  async updatePTTConfig(ptt: PTTConfig): Promise<StudioState> {
    return (await StudioService.updatePTTConfig(ptt)) as unknown as StudioState;
  }

  // 直接触发指定应用的单条动作
  async executeAction(targetId: string, actionId: ActionID): Promise<StudioState> {
    return (await StudioService.triggerAction(targetId, actionId)) as unknown as StudioState;
  }

  // 注入模拟 Agent 状态
  async simulateStatus(targetId: string, status: AgentStatus, detail?: string): Promise<StudioState> {
    return (await StudioService.simulateStatus(targetId, status, detail ?? "")) as unknown as StudioState;
  }

  // 保存自定义 AI 应用配置
  async saveCustomProfile(profile: CustomProfileInput): Promise<StudioState> {
    return (await StudioService.saveCustomProfile(
      profile as unknown as GeneratedCustomProfileInput
    )) as unknown as StudioState;
  }

  // 删除自定义 AI 应用配置
  async deleteCustomProfile(targetId: string): Promise<StudioState> {
    return (await StudioService.deleteCustomProfile(targetId)) as unknown as StudioState;
  }

  // 一键安装状态 Hook
  async installHook(targetId: string): Promise<StudioState> {
    return (await StudioService.installHook(targetId)) as unknown as StudioState;
  }

  // 卸载状态 Hook
  async uninstallHook(targetId: string): Promise<StudioState> {
    return (await StudioService.uninstallHook(targetId)) as unknown as StudioState;
  }

  // 清空近期活动日志
  async clearActivities(): Promise<StudioState> {
    return (await StudioService.clearActivities()) as unknown as StudioState;
  }

  // 归零持久化使用统计计数器
  async resetUsageStats(): Promise<StudioState> {
    return (await StudioService.resetUsageStats()) as unknown as StudioState;
  }

  // 触发 macOS 辅助功能权限请求弹窗
  async requestAccessibility(): Promise<StudioState> {
    return (await StudioService.requestAccessibility()) as unknown as StudioState;
  }

  // 打开 macOS 系统设置对应隐私面板
  async openSystemSettings(pane: "accessibility" | "input_monitoring"): Promise<void> {
    await StudioService.openSystemSettings(pane);
  }

  // 切换 AU05 设备连接模式
  async setTransportMode(mode: TransportMode): Promise<StudioState> {
    return (await StudioService.setTransportMode(mode)) as unknown as StudioState;
  }

  // 更新设备硬件与手势参数
  async updateHardwareSettings(settings: HardwareSettings): Promise<StudioState> {
    return (await StudioService.updateDeviceSettings(settings)) as unknown as StudioState;
  }

  // 重新连接 AU05 设备
  async reconnectDevice(): Promise<StudioState> {
    return (await StudioService.reconnectDevice()) as unknown as StudioState;
  }

  // 安全断开 AU05 设备
  async safeDisconnect(): Promise<StudioState> {
    return (await StudioService.safeDisconnectDevice()) as unknown as StudioState;
  }

  // 订阅 Go 端推送的状态快照事件
  onStateUpdated(handler: (state: StudioState) => void): () => void {
    return events.stateUpdated.on((payload) => {
      handler(payload as unknown as StudioState);
    });
  }
}

// 无头测试与本地开发使用的 HTTP JSON + SSE 桥接实现
class HttpBridge implements StudioBridge {
  readonly mode: BridgeMode = "http";
  private readonly baseUrl: string;
  private readonly token: string;

  // 初始化桥接服务地址与可选 Bearer 鉴权令牌
  constructor(baseUrl: string, token = "") {
    this.baseUrl = baseUrl;
    this.token = token;
  }

  // 发送统一的 JSON 请求并解析错误详情（支持 GET / POST / DELETE）
  private async request<T>(path: string, body?: unknown, methodOverride?: string): Promise<T> {
    // Step 1: 组装请求方法、请求头与 Bearer 令牌并发起 fetch 请求
    const headers: Record<string, string> = {};
    if (body !== undefined) headers["Content-Type"] = "application/json";
    if (this.token) headers["Authorization"] = `Bearer ${this.token}`;
    const method = methodOverride ?? (body === undefined ? "GET" : "POST");

    const res = await fetch(`${this.baseUrl}${path}`, {
      method,
      headers: Object.keys(headers).length > 0 ? headers : undefined,
      body: body === undefined ? undefined : JSON.stringify(body),
    });

    // Step 2: 失败响应提取结构化错误信息并抛出异常
    if (!res.ok) {
      let detail = "";
      try {
        const text = await res.text();
        if (text) {
          try {
            const parsed = JSON.parse(text) as { error?: string; message?: string };
            detail = parsed.error || parsed.message || text.trim();
          } catch {
            detail = text.trim();
          }
        }
      } catch {
        // 忽略读取错误体失败
      }
      throw new Error(detail || `请求失败 (${res.status})`);
    }

    // Step 3: 204 无内容直接返回，其余按 JSON 解析
    if (res.status === 204) return undefined as T;
    return (await res.json()) as T;
  }

  // 获取最新全量状态快照
  getState(): Promise<StudioState> {
    return this.request<StudioState>("/api/state");
  }
  // 更新主题模式
  setTheme(theme: ThemeMode): Promise<StudioState> {
    return this.request<StudioState>("/api/theme", { theme });
  }
  // 更新窗口材质样式
  setWindowStyle(style: WindowStyle): Promise<StudioState> {
    return this.request<StudioState>("/api/window-style", { style });
  }
  // 更新关闭窗口隐藏程序坞开关
  setHideDockOnClose(hide: boolean): Promise<StudioState> {
    return this.request<StudioState>("/api/hide-dock-on-close", { hide });
  }
  // 更新减少动效偏好
  setReducedMotion(enabled: boolean): Promise<StudioState> {
    return this.request<StudioState>("/api/reduced-motion", { enabled });
  }
  // 更新切层浮层提示开关
  setShowHud(enabled: boolean): Promise<StudioState> {
    return this.request<StudioState>("/api/show-hud", { enabled });
  }
  // 关闭首次引导卡片
  dismissOnboarding(): Promise<StudioState> {
    return this.request<StudioState>("/api/onboarding/dismiss", {});
  }
  // 恢复指定层默认键位
  resetLayer(layerIndex: number): Promise<StudioState> {
    return this.request<StudioState>("/api/layer/reset", { layerIndex });
  }
  // 运行一键系统自检
  runSelfCheck(): Promise<SelfCheckReport> {
    return this.request<SelfCheckReport>("/api/self-check", {});
  }
  // 导出 JSON 配置包
  async exportConfig(): Promise<string> {
    const res = await this.request<{ json: string }>("/api/config/export");
    return res.json;
  }
  // 导入并应用 JSON 配置包
  importConfig(rawJson: string): Promise<StudioState> {
    return this.request<StudioState>("/api/config/import", { json: rawJson });
  }
  // 切换路由模式
  setRoutingMode(mode: RoutingMode): Promise<StudioState> {
    return this.request<StudioState>("/api/routing-mode", { mode });
  }
  // 切换按键自动跳转目标应用开关
  setAutoJumpOnKey(enabled: boolean): Promise<StudioState> {
    return this.request<StudioState>("/api/auto-jump-on-key", { enabled });
  }
  // 开关单个 AI 应用生效状态
  setTargetEnabled(targetId: string, enabled: boolean): Promise<StudioState> {
    return this.request<StudioState>("/api/target/enabled", { targetId, enabled });
  }
  // 设置或恢复单条目标应用快捷键
  setTargetActionShortcut(targetId: string, actionId: ActionID, keys: string[]): Promise<StudioState> {
    return this.request<StudioState>("/api/target/shortcut", { targetId, actionId, keys });
  }
  // 批量恢复目标应用默认快捷键
  resetTargetShortcuts(targetId: string): Promise<StudioState> {
    return this.request<StudioState>("/api/target/shortcut/reset", { targetId });
  }
  // 仅在应用内锁定目标应用
  setLockedTarget(targetId: string): Promise<StudioState> {
    return this.request<StudioState>("/api/locked-target", { targetId });
  }
  // 显式聚焦目标应用窗口
  setActiveTarget(targetId: string, lock = false): Promise<StudioState> {
    return this.request<StudioState>("/api/active-target", { targetId, lock });
  }
  // 切换当前功能层
  setActiveLayer(layerIndex: number): Promise<StudioState> {
    return this.request<StudioState>("/api/active-layer", { layerIndex });
  }
  // 一键应用内置或自定义键位预设方案
  applyKeymapPreset(presetId: string): Promise<StudioState> {
    return this.request<StudioState>("/api/presets/apply", { presetId });
  }
  // 保存或更新用户自定义键位预设方案
  saveCustomKeymapPreset(req: SaveKeymapPresetRequest): Promise<StudioState> {
    return this.request<StudioState>("/api/presets/save", req);
  }
  // 删除用户自定义键位预设方案
  deleteCustomKeymapPreset(presetId: string): Promise<StudioState> {
    return this.request<StudioState>(`/api/presets/${encodeURIComponent(presetId)}`, undefined, "DELETE");
  }
  // 导出内置、自定义或当前实时键位预设 JSON
  async exportKeymapPreset(presetId: string): Promise<string> {
    const res = await this.request<{ json: string }>(`/api/presets/${encodeURIComponent(presetId)}/export`);
    return res.json;
  }
  // 导入外部键位预设 JSON 并可选立即启用
  importKeymapPreset(rawJson: string, applyNow: boolean): Promise<StudioState> {
    return this.request<StudioState>("/api/presets/import", { json: rawJson, applyNow });
  }
  // 保存单层键位配置
  updateLayer(layer: LayerConfig): Promise<StudioState> {
    return this.request<StudioState>("/api/layer", layer);
  }
  // 触发单次模拟控件手势
  triggerControl(control: ControlIndex, gesture: GestureKind): Promise<StudioState> {
    return this.request<StudioState>("/api/trigger", { control, gesture });
  }
  // 触发模拟按住/松开按键
  simulateKeyHold(control: ControlIndex, down: boolean): Promise<StudioState> {
    return this.request<StudioState>("/api/key-hold", { control, down });
  }
  // 更新豆包 PTT 配置
  updatePTTConfig(ptt: PTTConfig): Promise<StudioState> {
    return this.request<StudioState>("/api/ptt", ptt);
  }
  // 执行指定目标单条动作
  executeAction(targetId: string, actionId: ActionID): Promise<StudioState> {
    return this.request<StudioState>("/api/execute", { targetId, actionId });
  }
  // 注入模拟 Agent 状态
  simulateStatus(targetId: string, status: AgentStatus, detail?: string): Promise<StudioState> {
    return this.request<StudioState>("/api/simulate-status", { targetId, status, detail });
  }
  // 保存自定义 AI 应用配置
  saveCustomProfile(profile: CustomProfileInput): Promise<StudioState> {
    return this.request<StudioState>("/api/profiles", profile);
  }
  // 删除自定义 AI 应用配置
  deleteCustomProfile(targetId: string): Promise<StudioState> {
    return this.request<StudioState>("/api/profiles/delete", { targetId });
  }
  // 安装状态同步 Hook
  installHook(targetId: string): Promise<StudioState> {
    return this.request<StudioState>("/api/hooks/install", { targetId });
  }
  // 卸载状态同步 Hook
  uninstallHook(targetId: string): Promise<StudioState> {
    return this.request<StudioState>("/api/hooks/uninstall", { targetId });
  }
  // 清空近期活动日志
  clearActivities(): Promise<StudioState> {
    return this.request<StudioState>("/api/activities/clear", {});
  }
  // 归零持久化使用统计计数器
  resetUsageStats(): Promise<StudioState> {
    return this.request<StudioState>("/api/stats/reset", {});
  }
  // 请求 macOS 辅助功能权限
  requestAccessibility(): Promise<StudioState> {
    return this.request<StudioState>("/api/permissions/accessibility", {});
  }
  // 打开 macOS 系统设置对应面板
  async openSystemSettings(pane: "accessibility" | "input_monitoring"): Promise<void> {
    await this.request<void>("/api/permissions/open-settings", { pane });
  }
  // 切换 AU05 连接模式
  setTransportMode(mode: TransportMode): Promise<StudioState> {
    return this.request<StudioState>("/api/device/transport", { mode });
  }
  // 更新设备硬件与手势参数
  updateHardwareSettings(settings: HardwareSettings): Promise<StudioState> {
    return this.request<StudioState>("/api/device/settings", settings);
  }
  // 重新连接 AU05 设备
  reconnectDevice(): Promise<StudioState> {
    return this.request<StudioState>("/api/device/reconnect", {});
  }
  // 安全断开 AU05 设备
  safeDisconnect(): Promise<StudioState> {
    return this.request<StudioState>("/api/device/disconnect", {});
  }

  // 建立带指数退避重连与断线补同步的 SSE 状态订阅流
  onStateUpdated(handler: (state: StudioState) => void): () => void {
    // Step 1: 初始化重连状态与安全清理辅助函数
    let closed = false;
    let es: EventSource | null = null;
    let retryTimer: ReturnType<typeof setTimeout> | null = null;
    let backoffMs = 500;
    let needsResync = false;

    const handleEvent = (ev: MessageEvent) => {
      try {
        handler(JSON.parse(ev.data) as StudioState);
      } catch {
        // 忽略格式异常的 SSE 载荷
      }
    };

    const cleanupSource = () => {
      if (!es) return;
      es.removeEventListener("stateUpdated", handleEvent);
      es.onopen = null;
      es.onerror = null;
      es.close();
      es = null;
    };

    // Step 2: 定义指数退避重连与打开后补拉全量快照逻辑
    const scheduleReconnect = () => {
      if (closed || retryTimer !== null) return;
      const delay = backoffMs;
      backoffMs = Math.min(backoffMs * 2, 10000);
      retryTimer = setTimeout(() => {
        retryTimer = null;
        if (!closed) connect();
      }, delay);
    };

    const connect = () => {
      cleanupSource();
      if (closed) return;
      const sseUrl = this.token
        ? `${this.baseUrl}/api/events?token=${encodeURIComponent(this.token)}`
        : `${this.baseUrl}/api/events`;
      const source = new EventSource(sseUrl);
      es = source;
      source.addEventListener("stateUpdated", handleEvent);
      source.onopen = () => {
        backoffMs = 500;
        if (needsResync) {
          needsResync = false;
          this.getState().then((st) => { if (!closed) handler(st); }).catch(() => {});
        }
      };
      source.onerror = () => {
        needsResync = true;
        cleanupSource();
        scheduleReconnect();
      };
    };

    // Step 3: 立即建立连接并返回卸载清理函数
    connect();
    return () => {
      closed = true;
      if (retryTimer !== null) clearTimeout(retryTimer);
      retryTimer = null;
      cleanupSource();
    };
  }
}

// 按运行环境自动创建 MyGo / HTTP / Mock 状态桥接实例
export function createStudioBridge(): StudioBridge {
  if (isMyGo()) return new MyGoBridge();
  if (httpBaseUrl) return new HttpBridge(httpBaseUrl, httpBridgeToken);
  return new MockBridge();
}

export const studioBridge: StudioBridge = createStudioBridge();

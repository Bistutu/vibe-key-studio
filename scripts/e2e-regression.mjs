#!/usr/bin/env node
/**
 * Full-stack E2E regression suite for Vibe Key Studio.
 *
 * Pre-builds the real Go StudioService binary into an isolated temp directory, starts
 * `--headless-bridge` (`VIBE_KEY_MOCK_MACOS=1`, `VIBE_KEY_TRANSPORT=virtual`) + Vite
 * frontend with detached process groups for guaranteed zero-orphan teardown, and executes
 * full UX, animation, context-smart Hook, Push-to-Talk, Custom Profile CRUD, 1-Click
 * Self-Check, Hook Install, Config Export/Import, and Hardware Reconnect checks at both
 * 1120x740 and 940x640 viewports.
 *
 * Driver resolution:
 *   1. Playwright (`PLAYWRIGHT_MODULE`, `playwright`, or `playwright-core`) — primary (used in CI).
 *   2. Zero-dependency Node 22 native CDP WebSocket fallback against local Chrome/Chromium.
 *
 * Environment overrides:
 *   PLAYWRIGHT_MODULE              Path or module name for playwright/playwright-core
 *   PLAYWRIGHT_CHROMIUM_EXECUTABLE Optional Chromium/Chrome executable path
 *   E2E_SCREENSHOT_DIR             Optional directory to save verification screenshots
 */

import assert from "node:assert/strict";
import { execFileSync, spawn } from "node:child_process";
import fs from "node:fs";
import net from "node:net";
import os from "node:os";
import path from "node:path";
import { createRequire } from "node:module";
import { fileURLToPath } from "node:url";

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const repoRoot = path.resolve(__dirname, "..");
const require = createRequire(import.meta.url);

function tryLoadPlaywright() {
  const candidates = [
    process.env.PLAYWRIGHT_MODULE,
    "playwright",
    "playwright-core",
  ].filter(Boolean);

  for (const mod of candidates) {
    try {
      return require(mod);
    } catch {
      // try next candidate
    }
  }
  return null;
}

function findChromeExecutable() {
  const candidates = [
    process.env.PLAYWRIGHT_CHROMIUM_EXECUTABLE,
    "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
    "/Applications/Chromium.app/Contents/MacOS/Chromium",
    "/usr/bin/google-chrome",
    "/usr/bin/chromium",
    "/usr/bin/chromium-browser",
  ].filter(Boolean);
  for (const p of candidates) {
    if (fs.existsSync(p)) return p;
  }
  return "";
}

function findFreePort() {
  return new Promise((resolve, reject) => {
    const srv = net.createServer();
    srv.unref();
    srv.on("error", reject);
    srv.listen(0, "127.0.0.1", () => {
      const addr = srv.address();
      srv.close(() => resolve(addr.port));
    });
  });
}

async function waitForHttp(url, timeoutMs = 30000) {
  const deadline = Date.now() + timeoutMs;
  let lastErr;
  while (Date.now() < deadline) {
    try {
      const res = await fetch(url);
      if (res.ok) return res;
      lastErr = new Error(`HTTP ${res.status}`);
    } catch (err) {
      lastErr = err;
    }
    await new Promise((r) => setTimeout(r, 150));
  }
  throw new Error(`Timed out waiting for ${url}: ${lastErr}`);
}

function killProcessGroup(child) {
  if (!child || !child.pid || child.exitCode !== null) return;
  try {
    process.kill(-child.pid, "SIGTERM");
  } catch {
    try {
      child.kill("SIGTERM");
    } catch {
      // ignore
    }
  }
}

function forceKillProcessGroup(child) {
  if (!child || !child.pid || child.exitCode !== null) return;
  try {
    process.kill(-child.pid, "SIGKILL");
  } catch {
    try {
      child.kill("SIGKILL");
    } catch {
      // ignore
    }
  }
}

/**
 * Minimal zero-dependency Chrome DevTools Protocol driver using Node 22 built-in WebSocket.
 */
async function launchCDPDriver(tmpDir, consoleErrors, pageErrors) {
  const chromePath = findChromeExecutable();
  if (!chromePath) {
    throw new Error(
      "Neither Playwright nor local Chrome/Chromium was found. Set PLAYWRIGHT_MODULE or PLAYWRIGHT_CHROMIUM_EXECUTABLE."
    );
  }
  const cdpPort = await findFreePort();
  const profileDir = path.join(tmpDir, "chrome-profile");
  fs.mkdirSync(profileDir, { recursive: true });

  const chromeProc = spawn(
    chromePath,
    [
      "--headless=new",
      "--disable-gpu",
      "--no-first-run",
      "--no-default-browser-check",
      `--remote-debugging-port=${cdpPort}`,
      `--user-data-dir=${profileDir}`,
      "--window-size=1120,740",
      "about:blank",
    ],
    {
      detached: true,
      stdio: ["ignore", "pipe", "pipe"],
    }
  );

  await waitForHttp(`http://127.0.0.1:${cdpPort}/json/version`, 20000);
  const targetsRes = await fetch(`http://127.0.0.1:${cdpPort}/json/list`);
  const targets = await targetsRes.json();
  const pageTarget = targets.find((t) => t.type === "page") ?? targets[0];
  if (!pageTarget?.webSocketDebuggerUrl) {
    killProcessGroup(chromeProc);
    throw new Error("Could not find CDP page WebSocket target");
  }

  const ws = new WebSocket(pageTarget.webSocketDebuggerUrl);
  await new Promise((resolve, reject) => {
    ws.addEventListener("open", resolve, { once: true });
    ws.addEventListener("error", reject, { once: true });
  });

  let nextId = 1;
  const pending = new Map();
  ws.addEventListener("message", (ev) => {
    const msg = JSON.parse(String(ev.data));
    if (msg.id && pending.has(msg.id)) {
      const { resolve, reject } = pending.get(msg.id);
      pending.delete(msg.id);
      if (msg.error) reject(new Error(msg.error.message || JSON.stringify(msg.error)));
      else resolve(msg.result);
      return;
    }
    if (msg.method === "Runtime.consoleAPICalled" && msg.params?.type === "error") {
      const text = (msg.params.args || []).map((a) => a.value ?? a.description ?? "").join(" ");
      consoleErrors.push(text);
    }
    if (msg.method === "Runtime.exceptionThrown") {
      pageErrors.push(msg.params?.exceptionDetails?.text || "Runtime.exceptionThrown");
    }
  });

  function send(method, params = {}) {
    const id = nextId++;
    return new Promise((resolve, reject) => {
      pending.set(id, { resolve, reject });
      ws.send(JSON.stringify({ id, method, params }));
    });
  }

  await send("Page.enable");
  await send("Runtime.enable");
  await send("Emulation.setDeviceMetricsOverride", {
    width: 1120,
    height: 740,
    deviceScaleFactor: 1,
    mobile: false,
  });

  async function evalJS(expression) {
    const res = await send("Runtime.evaluate", {
      expression,
      awaitPromise: true,
      returnByValue: true,
    });
    if (res.exceptionDetails) {
      throw new Error(res.exceptionDetails.text || "JS evaluation failed");
    }
    return res.result?.value;
  }

  async function waitFor(predicateJS, timeoutMs = 15000, label = predicateJS) {
    const deadline = Date.now() + timeoutMs;
    while (Date.now() < deadline) {
      if (await evalJS(`Boolean((() => { ${predicateJS} })())`)) return;
      await new Promise((r) => setTimeout(r, 80));
    }
    throw new Error(`CDP waitFor timed out: ${label}`);
  }

  return {
    name: "cdp-native",
    async goto(url) {
      await send("Page.navigate", { url });
      await waitFor(`return document.readyState === "complete"`, 20000, "document.readyState");
    },
    async setViewport(width, height) {
      await send("Emulation.setDeviceMetricsOverride", {
        width,
        height,
        deviceScaleFactor: 1,
        mobile: false,
      });
    },
    async waitVisible(testId) {
      await waitFor(
        `const el = document.querySelector('[data-testid="${testId}"]'); if (!el) return false; const st = getComputedStyle(el); const r = el.getBoundingClientRect(); return st.display !== "none" && st.visibility !== "hidden" && r.width > 0 && r.height > 0;`,
        15000,
        `visible:${testId}`
      );
    },
    async waitHiddenOrDetached(testId) {
      await waitFor(
        `const el = document.querySelector('[data-testid="${testId}"]'); if (!el) return true; const st = getComputedStyle(el); const r = el.getBoundingClientRect(); return st.display === "none" || st.visibility === "hidden" || r.width === 0 || r.height === 0;`,
        15000,
        `hidden:${testId}`
      );
    },
    async count(testId) {
      return await evalJS(`document.querySelectorAll('[data-testid="${testId}"]').length`);
    },
    async click(testId) {
      await this.waitVisible(testId);
      await evalJS(`(() => {
        const el = document.querySelector('[data-testid="${testId}"]');
        if (!el) throw new Error("Missing ${testId}");
        el.dispatchEvent(new PointerEvent("pointerdown", { bubbles: true, cancelable: true, pointerId: 1 }));
        el.dispatchEvent(new PointerEvent("pointerup", { bubbles: true, cancelable: true, pointerId: 1 }));
        el.click();
      })()`);
    },
    async pointerDown(testId) {
      await this.waitVisible(testId);
      await evalJS(`document.querySelector('[data-testid="${testId}"]')?.dispatchEvent(new PointerEvent("pointerdown", { bubbles: true, cancelable: true, pointerId: 1 }))`);
    },
    async pointerUp(testId) {
      await evalJS(`document.querySelector('[data-testid="${testId}"]')?.dispatchEvent(new PointerEvent("pointerup", { bubbles: true, cancelable: true, pointerId: 1 }))`);
    },
    async fill(testId, value) {
      await this.waitVisible(testId);
      await evalJS(`(() => {
        const el = document.querySelector('[data-testid="${testId}"]');
        if (!el) throw new Error("Missing ${testId}");
        const proto = el.tagName === "TEXTAREA" ? HTMLTextAreaElement.prototype : HTMLInputElement.prototype;
        Object.getOwnPropertyDescriptor(proto, "value").set.call(el, ${JSON.stringify(value)});
        el.dispatchEvent(new Event("input", { bubbles: true }));
        el.dispatchEvent(new Event("change", { bubbles: true }));
      })()`);
    },
    async setChecked(testId, checked) {
      await this.waitVisible(testId);
      await evalJS(`(() => {
        const el = document.querySelector('[data-testid="${testId}"]');
        if (!el) throw new Error("Missing ${testId}");
        if (el.checked !== ${Boolean(checked)}) el.click();
      })()`);
    },
    async inputValue(testId) {
      await this.waitVisible(testId);
      return await evalJS(`document.querySelector('[data-testid="${testId}"]')?.value ?? ""`);
    },
    async innerText(testId) {
      await this.waitVisible(testId);
      return await evalJS(`document.querySelector('[data-testid="${testId}"]')?.innerText ?? ""`);
    },
    async waitExpr(expr) {
      await waitFor(`return Boolean(${expr});`, 15000, expr);
    },
    async evalExpr(expr) {
      return await evalJS(expr);
    },
    async screenshot(filePath) {
      const { data } = await send("Page.captureScreenshot", { format: "png" });
      fs.writeFileSync(filePath, Buffer.from(data, "base64"));
    },
    async sleep(ms) {
      await new Promise((r) => setTimeout(r, ms));
    },
    async close() {
      try {
        ws.close();
      } catch {
        // ignore
      }
      killProcessGroup(chromeProc);
      await new Promise((r) => setTimeout(r, 250));
      forceKillProcessGroup(chromeProc);
    },
  };
}

async function launchPlaywrightDriver(pw, consoleErrors, pageErrors) {
  const launchOpts = { headless: true };
  let browser;
  if (process.env.PLAYWRIGHT_CHROMIUM_EXECUTABLE) {
    launchOpts.executablePath = process.env.PLAYWRIGHT_CHROMIUM_EXECUTABLE;
    browser = await pw.chromium.launch(launchOpts);
  } else {
    try {
      browser = await pw.chromium.launch(launchOpts);
    } catch (err) {
      const fallback = findChromeExecutable();
      if (!fallback) throw err;
      browser = await pw.chromium.launch({ headless: true, executablePath: fallback });
    }
  }

  const context = await browser.newContext({ viewport: { width: 1120, height: 740 } });
  const page = await context.newPage();
  page.on("console", (msg) => {
    if (msg.type() === "error") consoleErrors.push(msg.text());
  });
  page.on("pageerror", (err) => pageErrors.push(String(err)));

  return {
    name: "playwright",
    async goto(url) {
      await page.goto(url, { waitUntil: "networkidle" });
    },
    async setViewport(width, height) {
      await page.setViewportSize({ width, height });
    },
    async waitVisible(testId) {
      await page.getByTestId(testId).waitFor({ state: "visible" });
    },
    async waitHiddenOrDetached(testId) {
      await page.getByTestId(testId).waitFor({ state: "hidden" });
    },
    async count(testId) {
      return await page.getByTestId(testId).count();
    },
    async click(testId) {
      await page.getByTestId(testId).click();
    },
    async pointerDown(testId) {
      await page.getByTestId(testId).dispatchEvent("pointerdown");
    },
    async pointerUp(testId) {
      await page.getByTestId(testId).dispatchEvent("pointerup");
    },
    async fill(testId, value) {
      await page.getByTestId(testId).fill(value);
    },
    async setChecked(testId, checked) {
      if (checked) await page.getByTestId(testId).check();
      else await page.getByTestId(testId).uncheck();
    },
    async inputValue(testId) {
      return await page.getByTestId(testId).inputValue();
    },
    async innerText(testId) {
      return await page.getByTestId(testId).innerText();
    },
    async waitExpr(expr) {
      await page.waitForFunction(expr);
    },
    async evalExpr(expr) {
      return await page.evaluate(expr);
    },
    async screenshot(filePath) {
      await page.screenshot({ path: filePath });
    },
    async sleep(ms) {
      await page.waitForTimeout(ms);
    },
    async close() {
      await browser.close().catch(() => {});
    },
  };
}

async function main() {
  const tmpDir = fs.mkdtempSync(path.join(os.tmpdir(), "vibe-key-e2e-"));
  const bridgePort = await findFreePort();
  const hookPort = await findFreePort();
  const vitePort = await findFreePort();

  const bridgeUrl = `http://127.0.0.1:${bridgePort}`;
  const hookUrl = `http://127.0.0.1:${hookPort}`;
  const appUrl = `http://127.0.0.1:${vitePort}`;
  const screenshotDir = process.env.E2E_SCREENSHOT_DIR || "";
  if (screenshotDir) {
    fs.mkdirSync(screenshotDir, { recursive: true });
  }

  let goProc;
  let viteProc;
  let driver;
  const goLogs = [];
  const viteLogs = [];

  try {
    // Pre-build Go binary into temp dir so killing goProc leaves zero orphaned `go run` child processes.
    const bridgeBin = path.join(tmpDir, "vibe-key-studio-e2e");
    console.log(`[e2e] building Go headless bridge binary (${bridgeBin})...`);
    execFileSync("go", ["build", "-o", bridgeBin, "."], {
      cwd: repoRoot,
      env: { ...process.env, CGO_ENABLED: "0" },
      stdio: "pipe",
    });

    console.log(`[e2e] starting Go headless bridge on ${bridgeUrl} (hook=${hookUrl})...`);
    goProc = spawn(bridgeBin, ["--headless-bridge", `127.0.0.1:${bridgePort}`], {
      cwd: repoRoot,
      detached: true,
      env: {
        ...process.env,
        VIBE_KEY_CONFIG_DIR: path.join(tmpDir, "config"),
        VIBE_KEY_HOOK_HOME: path.join(tmpDir, "home"),
        VIBE_KEY_HOOK_PORT: String(hookPort),
        VIBE_KEY_MOCK_MACOS: "1",
        VIBE_KEY_TRANSPORT: "virtual",
      },
      stdio: ["ignore", "pipe", "pipe"],
    });
    goProc.stdout.on("data", (d) => goLogs.push(d.toString()));
    goProc.stderr.on("data", (d) => goLogs.push(d.toString()));

    await waitForHttp(`${bridgeUrl}/health`, 30000);

    console.log(`[e2e] starting Vite frontend on ${appUrl}...`);
    viteProc = spawn(
      "npm",
      ["--prefix", "frontend", "run", "dev", "--", "--host", "127.0.0.1", "--port", String(vitePort), "--strictPort"],
      {
        cwd: repoRoot,
        detached: true,
        env: {
          ...process.env,
          VITE_BRIDGE_HTTP_URL: bridgeUrl,
        },
        stdio: ["ignore", "pipe", "pipe"],
      }
    );
    viteProc.stdout.on("data", (d) => viteLogs.push(d.toString()));
    viteProc.stderr.on("data", (d) => viteLogs.push(d.toString()));

    await waitForHttp(appUrl, 30000);

    const consoleErrors = [];
    const pageErrors = [];
    const pw = tryLoadPlaywright();
    driver = pw
      ? await launchPlaywrightDriver(pw, consoleErrors, pageErrors)
      : await launchCDPDriver(tmpDir, consoleErrors, pageErrors);
    console.log(`[e2e] browser driver ready: ${driver.name}`);

    await driver.goto(appUrl);
    await driver.waitVisible("vibe-key-deck");

    // 1. Restrained topbar (no engineering bridge-mode badge) & zero horizontal overflow at 1120x740.
    assert.equal(await driver.count("bridge-mode"), 0, "bridge-mode engineering badge must not appear in topbar");
    const overflow1120 = await driver.evalExpr("document.documentElement.scrollWidth > window.innerWidth");
    assert.equal(overflow1120, false, "unexpected horizontal overflow at 1120x740");

    // 2. Theme switching (Light / Dark).
    await driver.click("theme-light");
    await driver.waitExpr('document.documentElement.dataset.theme === "light"');
    if (screenshotDir) await driver.screenshot(path.join(screenshotDir, "01-deck-light.png"));

    await driver.click("theme-dark");
    await driver.waitExpr('document.documentElement.dataset.theme === "dark"');
    if (screenshotDir) await driver.screenshot(path.join(screenshotDir, "02-deck-dark.png"));

    // 3. Live dynamic key labels on real HTTP Hook PermissionRequest:
    //    VibeKeyDeck.vue uses 1-indexed keys: deck-key-1 (PTT), deck-key-2 (smart_confirm), deck-key-3 (smart_cancel).
    const key2Initial = await driver.innerText("deck-key-2");
    assert.match(key2Initial, /发送消息/, `expected Key 2 (deck-key-2) to show 发送消息 while idle, got: ${key2Initial}`);

    const hookRes = await fetch(`${hookUrl}/v1/hook/antigravity`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ hookEventName: "PermissionRequest", detail: "E2E 等待批准" }),
    });
    assert.equal(hookRes.status, 200, "hook POST must return 200");

    await driver.waitExpr(
      '(document.querySelector(\'[data-testid="deck-key-2"]\')?.textContent || "").includes("批准操作")'
    );
    const key3Approval = await driver.innerText("deck-key-3");
    assert.match(key3Approval, /拒绝操作/, `expected Key 3 (deck-key-3) to show 拒绝操作 on PermissionRequest, got: ${key3Approval}`);

    // Trigger Key 2 short press -> smart_confirm resolves to approve.
    await driver.click("deck-key-2");
    await driver.waitExpr(
      '(document.querySelector(\'[data-testid="activity-feed"]\')?.textContent || "").includes("批准")'
    );

    // 4. Push-to-Talk hold/release on Key 1 (deck-key-1).
    await driver.pointerDown("deck-key-1");
    await driver.waitVisible("topbar-ptt-badge");
    await driver.pointerUp("deck-key-1");
    await driver.waitHiddenOrDetached("topbar-ptt-badge");

    // 5. Layer switching (layer-tab-0/1/2) & Reset Default Layer.
    await driver.click("layer-tab-1");
    await driver.waitExpr(
      '(document.querySelector(\'[data-testid="deck-key-1"]\')?.textContent || "").includes("Antigravity")'
    );
    await driver.click("layer-tab-2");
    await driver.click("layer-tab-0");
    await driver.click("reset-layer-btn");

    // 6. Targets tab: Custom profile CRUD.
    await driver.click("tab-targets");
    await driver.waitVisible("targets-grid");
    await driver.click("add-custom-app-btn");
    await driver.waitVisible("custom-profile-modal");
    await driver.fill("custom-app-name", "Qoder E2E");
    await driver.fill("custom-app-bundle-id", "com.qoder.e2e");
    await driver.click("custom-app-submit");
    await driver.waitVisible("target-card-qoder-e2e");
    await driver.click("target-delete-qoder-e2e");
    await driver.waitHiddenOrDetached("target-card-qoder-e2e");

    // 7. Integrations tab: 1-Click Self-Check + Hook Install.
    await driver.click("tab-integrations");
    await driver.waitVisible("self-check-card");
    await driver.click("run-self-check-btn");
    await driver.waitVisible("self-check-results");
    if (screenshotDir) await driver.screenshot(path.join(screenshotDir, "03-integrations-selfcheck.png"));

    await driver.click("hook-install-antigravity");
    await driver.waitExpr(
      '(document.querySelector(\'[data-testid="hook-status-antigravity"]\')?.textContent || "").includes("已安装")'
    );

    // 8. Hardware tab: Reduced Motion, Config Export/Import round-trip, Disconnect/Reconnect persistence.
    await driver.click("tab-hardware");
    await driver.waitVisible("experience-config-card");

    await driver.setChecked("reduced-motion-toggle", true);
    await driver.waitExpr('document.documentElement.dataset.reducedMotion === "true"');

    await driver.click("export-config-btn");
    await driver.waitVisible("config-json-textarea");
    const exportedJson = await driver.inputValue("config-json-textarea");
    assert.ok(exportedJson.includes('"reducedMotion": true'), "exported config JSON must include reducedMotion=true");

    await driver.setChecked("reduced-motion-toggle", false);
    await driver.waitExpr('document.documentElement.dataset.reducedMotion === "false"');

    await driver.click("config-import-submit");
    await driver.waitExpr('document.documentElement.dataset.reducedMotion === "true"');

    await driver.click("hardware-settings-save");
    await driver.click("hardware-disconnect-btn");
    await driver.waitExpr(
      '(document.querySelector(\'[data-testid="hardware-connection-badge"]\')?.textContent || "").includes("未连接")'
    );
    await driver.click("hardware-reconnect-btn");
    await driver.waitExpr(
      '(document.querySelector(\'[data-testid="hardware-connection-badge"]\')?.textContent || "").includes("已连接")'
    );
    if (screenshotDir) await driver.screenshot(path.join(screenshotDir, "04-hardware-config.png"));

    // 9. Compact viewport check (940x640 minimum window size) across all 4 tabs.
    await driver.setViewport(940, 640);
    for (const tab of ["tab-deck", "tab-targets", "tab-integrations", "tab-hardware"]) {
      await driver.click(tab);
      await driver.sleep(150);
      const overflow940 = await driver.evalExpr("document.documentElement.scrollWidth > window.innerWidth");
      assert.equal(overflow940, false, `unexpected horizontal overflow at 940x640 on ${tab}`);
    }

    assert.deepEqual(consoleErrors, [], `unexpected console errors: ${consoleErrors.join("; ")}`);
    assert.deepEqual(pageErrors, [], `unexpected page errors: ${pageErrors.join("; ")}`);

    console.log(`[e2e] PASS (${driver.name}): all full-stack Vibe Key Studio E2E checks succeeded!`);
  } catch (err) {
    console.error("[e2e] FAIL:", err);
    if (goLogs.length) console.error("[e2e] go logs:\n" + goLogs.join(""));
    if (viteLogs.length) console.error("[e2e] vite logs:\n" + viteLogs.join(""));
    process.exitCode = 1;
  } finally {
    if (driver) await driver.close().catch(() => {});
    killProcessGroup(viteProc);
    killProcessGroup(goProc);
    await new Promise((r) => setTimeout(r, 250));
    forceKillProcessGroup(viteProc);
    forceKillProcessGroup(goProc);
    fs.rmSync(tmpDir, { recursive: true, force: true });
  }
}

main();

#!/usr/bin/env node
/**
 * Full-stack E2E regression suite for Keymote (Meso Native macOS UI).
 *
 * Pre-builds the real Go StudioService binary into an isolated temp directory, starts
 * `--headless-bridge` (`VIBE_KEY_MOCK_MACOS=1`, `VIBE_KEY_TRANSPORT=virtual`) + Vite
 * frontend with detached process groups and SIGINT/SIGTERM cleanup handlers for guaranteed
 * zero-orphan teardown, and executes full Meso shell, zero-surprise sidebar app switching,
 * virtual hardware preview vs opt-in real trigger, live HTTP Hook dynamic key previews,
 * Push-to-Talk, Layer Reset mutation, Custom Profile CRUD, Settings (General/WindowStyle/
 * HideDock/Device/Integrations/Permissions/Data), and proportional scaling checks at
 * 780x550 (min), 880x620 (default), and 1080x760 (max) viewports.
 *
 * Driver resolution:
 *   1. Playwright (`PLAYWRIGHT_MODULE`, `playwright`, or `playwright-core`) — primary (used in CI).
 *   2. Zero-dependency Node 22 native CDP WebSocket fallback against local Chrome/Chromium.
 */

import assert from "node:assert/strict";
import { execFileSync, spawn } from "node:child_process";
import crypto from "node:crypto";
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

/**
 * Reserves `count` distinct ephemeral loopback ports simultaneously before releasing
 * them to avoid sequential port-reuse races.
 */
async function findFreePorts(count) {
  const servers = [];
  const ports = [];
  try {
    for (let i = 0; i < count; i++) {
      const srv = net.createServer();
      srv.unref();
      await new Promise((resolve, reject) => {
        srv.once("error", reject);
        srv.listen(0, "127.0.0.1", resolve);
      });
      servers.push(srv);
      ports.push(srv.address().port);
    }
  } finally {
    await Promise.all(
      servers.map((srv) => new Promise((resolve) => srv.close(() => resolve())))
    );
  }
  return ports;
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
  const [cdpPort] = await findFreePorts(1);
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
      "--window-size=880,620",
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
  let wsClosed = false;
  const pending = new Map();

  function rejectAllPending(reason) {
    wsClosed = true;
    for (const [, { reject }] of pending) {
      reject(reason);
    }
    pending.clear();
  }

  ws.addEventListener("close", () => {
    rejectAllPending(new Error("CDP WebSocket closed unexpectedly"));
  });
  ws.addEventListener("error", () => {
    rejectAllPending(new Error("CDP WebSocket encountered an error"));
  });
  chromeProc.once("exit", (code) => {
    rejectAllPending(new Error(`Headless Chrome exited prematurely (code=${code})`));
  });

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
    if (wsClosed) {
      return Promise.reject(new Error(`CDP WebSocket closed before ${method}`));
    }
    const id = nextId++;
    return new Promise((resolve, reject) => {
      pending.set(id, { resolve, reject });
      ws.send(JSON.stringify({ id, method, params }));
    });
  }

  await send("Page.enable");
  await send("Runtime.enable");
  await send("Emulation.setDeviceMetricsOverride", {
    width: 880,
    height: 620,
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
    chromeProc,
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
      const needsPointer = /^deck-key-[123]$/.test(testId) || testId === "deck-knob-press";
      if (needsPointer) {
        await evalJS(`(() => {
          const el = document.querySelector('[data-testid="${testId}"]');
          if (!el) throw new Error("Missing ${testId}");
          el.dispatchEvent(new PointerEvent("pointerdown", { bubbles: true, cancelable: true, pointerId: 1 }));
          el.dispatchEvent(new PointerEvent("pointerup", { bubbles: true, cancelable: true, pointerId: 1 }));
          el.click();
        })()`);
      } else {
        await evalJS(`(() => {
          const el = document.querySelector('[data-testid="${testId}"]');
          if (!el) throw new Error("Missing ${testId}");
          el.click();
        })()`);
      }
    },
    async selectMacOption(selectTestId, optionValue) {
      await this.waitVisible(selectTestId);
      await evalJS(`document.querySelector('[data-testid="${selectTestId}"]')?.scrollIntoView({ block: "nearest" })`);
      await this.click(selectTestId);
      await waitFor(
        `return !!document.querySelector('[data-option-value="${optionValue}"]');`,
        10000,
        `option:${optionValue}`
      );
      await evalJS(`document.querySelector('[data-option-value="${optionValue}"]')?.click()`);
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
        const current = el.tagName === "INPUT" ? Boolean(el.checked) : el.getAttribute("aria-checked") === "true";
        if (current !== ${Boolean(checked)}) el.click();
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
      wsClosed = true;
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

  const context = await browser.newContext({ viewport: { width: 880, height: 620 } });
  const page = await context.newPage();
  page.on("console", (msg) => {
    if (msg.type() === "error") consoleErrors.push(msg.text());
  });
  page.on("pageerror", (err) => pageErrors.push(String(err)));

  return {
    name: "playwright",
    async goto(url) {
      await page.goto(url, { waitUntil: "domcontentloaded" });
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
    async selectMacOption(selectTestId, optionValue) {
      const trigger = page.getByTestId(selectTestId);
      await trigger.scrollIntoViewIfNeeded();
      await trigger.click();
      const option = page.locator(`[data-option-value="${optionValue}"]`).first();
      await option.waitFor({ state: "visible" });
      await option.click();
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
      const loc = page.getByTestId(testId);
      const tag = await loc.evaluate((el) => el.tagName);
      if (tag === "INPUT") {
        if (checked) await loc.check();
        else await loc.uncheck();
      } else {
        const cur = (await loc.getAttribute("aria-checked")) === "true";
        if (cur !== checked) await loc.click();
      }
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
  const tmpDir = fs.mkdtempSync(path.join(os.tmpdir(), "keymote-e2e-"));
  const [bridgePort, hookPort, vitePort] = await findFreePorts(3);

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
  let cleanedUp = false;
  const goLogs = [];
  const viteLogs = [];

  async function cleanup() {
    if (cleanedUp) return;
    cleanedUp = true;
    if (driver) await driver.close().catch(() => {});
    killProcessGroup(viteProc);
    killProcessGroup(goProc);
    await new Promise((r) => setTimeout(r, 250));
    forceKillProcessGroup(viteProc);
    forceKillProcessGroup(goProc);
    fs.rmSync(tmpDir, { recursive: true, force: true });
  }

  const onSignal = (sig) => {
    console.error(`[e2e] received ${sig}, cleaning up...`);
    cleanup().finally(() => process.exit(130));
  };
  process.once("SIGINT", onSignal);
  process.once("SIGTERM", onSignal);

  try {
    // Pre-build Go binary into temp dir so killing goProc leaves zero orphaned `go run` child processes.
    const bridgeBin = path.join(tmpDir, "keymote-e2e");
    console.log(`[e2e] building Go headless bridge binary (${bridgeBin})...`);
    execFileSync("go", ["build", "-o", bridgeBin, "."], {
      cwd: repoRoot,
      env: { ...process.env, CGO_ENABLED: "0" },
      stdio: "pipe",
    });

    const bridgeToken = crypto.randomBytes(16).toString("hex");
    const isolatedHome = path.join(tmpDir, "home");
    fs.mkdirSync(isolatedHome, { recursive: true });
    console.log(`[e2e] starting Go headless bridge on ${bridgeUrl} (hook=${hookUrl}, token-auth=on)...`);
    goProc = spawn(bridgeBin, ["--headless-bridge", `127.0.0.1:${bridgePort}`], {
      cwd: repoRoot,
      detached: true,
      env: {
        ...process.env,
        HOME: isolatedHome,
        VIBE_KEY_BRIDGE_TOKEN: bridgeToken,
        VIBE_KEY_CONFIG_DIR: path.join(tmpDir, "config"),
        VIBE_KEY_HOOK_HOME: isolatedHome,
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
          VITE_BRIDGE_HTTP_TOKEN: bridgeToken,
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
    await driver.waitVisible("home-view");

    // 1. Meso 2-Pane Shell checks at default 880x620:
    //    - Home overview widgets visible (greeting, hero AU05, stats, battery)
    //    - Zero forbidden transition-all classes
    //    - Zero horizontal overflow
    //    - Sidebar bottom controls pinned cleanly inside viewport
    //    - MyGo drag region uses `--app-region: drag`
    await driver.waitVisible("home-greeting");
    await driver.waitVisible("home-au05-hero");
    await driver.waitVisible("home-stats-card");
    await driver.waitVisible("home-battery-card");
    assert.equal(await driver.count("bridge-mode"), 0, "bridge-mode engineering badge must not appear");

    const overflow880 = await driver.evalExpr("document.documentElement.scrollWidth > window.innerWidth");
    assert.equal(overflow880, false, "unexpected horizontal overflow at 880x620");
    const hasTransitionAll = await driver.evalExpr('document.querySelectorAll(".transition-all").length > 0');
    assert.equal(hasTransitionAll, false, "rendered DOM must not use forbidden transition-all utility");
    const footerInView880 = await driver.evalExpr(
      '(() => { const el = document.querySelector(\'[data-testid="open-settings-btn"]\'); return !!el && el.getBoundingClientRect().bottom <= window.innerHeight; })()'
    );
    assert.equal(footerInView880, true, "sidebar footer (open-settings-btn) must not clip below viewport at 880x620");
    const usesMyGoDrag = await driver.evalExpr(
      '(() => { const el = document.querySelector(".macos-drag"); return !!el && getComputedStyle(el).getPropertyValue("--app-region").trim() === "drag"; })()'
    );
    assert.equal(usesMyGoDrag, true, ".macos-drag must declare --app-region: drag for mygo@v0.11.1");

    // Helper to query live authenticated Go backend state directly.
    const getBackendState = async () => {
      const r = await fetch(`${bridgeUrl}/api/state`, {
        headers: { Authorization: `Bearer ${bridgeToken}` },
      });
      assert.equal(r.status, 200);
      return await r.json();
    };

    // Verify authenticated HTTP bridge rejects unauthenticated requests (401) and lock target onto antigravity
    // so local processes on developer machines cannot hijack auto_follow.
    const unauthRes = await fetch(`${bridgeUrl}/api/state`);
    assert.equal(unauthRes.status, 401, "unauthenticated /api/state must return 401 when token is enabled");
    const lockRes = await fetch(`${bridgeUrl}/api/locked-target`, {
      method: "POST",
      headers: {
        "Content-Type": "application/json",
        Authorization: `Bearer ${bridgeToken}`,
      },
      body: JSON.stringify({ targetId: "antigravity" }),
    });
    assert.equal(lockRes.status, 200, "lock antigravity via /api/locked-target must return 200");

    // 2. Airy 5-item Meso sidebar + AppsView Hub (`nav-apps`) + zero-surprise drill-down:
    //    Test `home-open-device-btn` CTA, `apps-search-input`, `apps-filter-enabled`, inline `app-row-enabled-codex`,
    //    and clicking `app-row-codex` -> opens `AI 应用 › Codex` (AppProfileView) with ZERO external OS launches!
    await driver.waitVisible("nav-apps");
    await driver.waitVisible("sidebar-apps-count");
    const sidebarAppsCount = (await driver.innerText("sidebar-apps-count")).trim();
    assert.equal(
      sidebarAppsCount,
      "10/10",
      `expected sidebar-apps-count to show 10/10, got: ${sidebarAppsCount}`
    );
    assert.equal(await driver.count("sidebar-active-context"), 0, "redundant sidebar-active-context pill must be removed");
    assert.equal(await driver.count("home-permission-banner"), 0, "redundant home-permission-banner must be removed");
    await driver.click("home-open-device-btn");
    await driver.waitVisible("device-studio-view");
    await driver.click("nav-home");
    await driver.waitVisible("home-view");

    const beforeAppClickState = await getBackendState();
    await driver.click("nav-apps");
    await driver.waitVisible("apps-view");
    await driver.waitVisible("app-row-codex");

    // Search & filter in AppsView Hub
    await driver.fill("apps-search-input", "Codex");
    await driver.waitVisible("app-row-codex");
    await driver.fill("apps-search-input", "");
    await driver.click("apps-filter-enabled");
    await driver.waitVisible("app-row-codex");
    await driver.click("apps-filter-all");

    // Inline per-app enable switch in AppsView Hub (`app-row-enabled-codex`)
    await driver.setChecked("app-row-enabled-codex", false);
    await driver.waitExpr(
      'document.querySelector(\'[data-testid="app-row-enabled-codex"]\')?.checked === false'
    );
    {
      const deadline = Date.now() + 8000;
      let disabled = false;
      while (Date.now() < deadline) {
        if (((await getBackendState()).targets || []).find((t) => t.id === "codex")?.enabled === false) {
          disabled = true;
          break;
        }
        await driver.sleep(60);
      }
      assert.equal(disabled, true, "disabling Codex via inline app-row-enabled-codex must persist enabled=false");
    }
    await driver.setChecked("app-row-enabled-codex", true);
    await driver.waitExpr(
      'document.querySelector(\'[data-testid="app-row-enabled-codex"]\')?.checked === true'
    );
    {
      const deadline = Date.now() + 8000;
      let reenabled = false;
      while (Date.now() < deadline) {
        if (((await getBackendState()).targets || []).find((t) => t.id === "codex")?.enabled === true) {
          reenabled = true;
          break;
        }
        await driver.sleep(60);
      }
      assert.equal(reenabled, true, "re-enabling Codex via inline app-row-enabled-codex must persist enabled=true");
    }

    // Drill-down to AppProfileView (zero external OS launches!)
    await driver.click("app-row-codex");
    await driver.waitVisible("app-profile-view");
    const profileTitle = await driver.innerText("app-profile-name");
    assert.match(profileTitle, /Codex/, `expected Codex profile view, got: ${profileTitle}`);
    const breadcrumbCodex = await driver.innerText("sheet-breadcrumb");
    assert.match(breadcrumbCodex, /Codex/, `expected breadcrumb to include Codex, got: ${breadcrumbCodex}`);
    await driver.sleep(120);
    const afterAppClickState = await getBackendState();
    assert.equal(
      afterAppClickState.activeTargetId,
      beforeAppClickState.activeTargetId,
      "clicking app-row-codex must NOT hijack activeTargetId or call FocusTarget"
    );
    assert.equal(
      (afterAppClickState.activities || []).length,
      (beforeAppClickState.activities || []).length,
      "clicking app-row-codex must NOT log or trigger any FocusTarget OS action"
    );

    // 2b. Per-App Enable (`app-enabled-switch`) on AppProfileView disables `app-lock-switch`, then re-enables!
    await driver.setChecked("app-enabled-switch", false);
    const codexDisabledState = await getBackendState();
    assert.equal(
      (codexDisabledState.targets || []).find((t) => t.id === "codex")?.enabled,
      false,
      "disabling Codex via app-enabled-switch must persist enabled=false"
    );
    const lockDisabledWhenOff = await driver.evalExpr(
      'Boolean(document.querySelector(\'[data-testid="app-lock-switch"]\')?.disabled)'
    );
    assert.equal(lockDisabledWhenOff, true, "app-lock-switch must be disabled when target is disabled");
    await driver.setChecked("app-enabled-switch", true);
    await driver.waitExpr(
      'document.querySelector(\'[data-testid="app-enabled-switch"]\')?.checked === true'
    );
    assert.equal(
      ((await getBackendState()).targets || []).find((t) => t.id === "codex")?.enabled,
      true,
      "re-enabling Codex via app-enabled-switch must persist enabled=true"
    );

    // Back / forward breadcrumb history + Home routing-mode switch + sidebar collapse/expand.
    await driver.click("nav-back");
    await driver.waitVisible("apps-view");
    await driver.click("nav-home");
    await driver.waitVisible("home-view");
    assert.equal(await driver.count("home-target-select"), 0, "duplicate home-target-select dropdown must be removed");
    assert.equal(await driver.count("routing-mode-toggle"), 0, "old horizontal routing-mode-toggle card must be removed");
    await driver.waitVisible("home-target-rail");
    await driver.waitVisible("home-target-auto");
    await driver.waitVisible("home-target-codex");
    await driver.waitVisible("home-target-workbuddy");
    const beforeRailActivities = ((await getBackendState()).activities || []).length;
    const readRailOrder = () =>
      driver.evalExpr(
        'Array.from(document.querySelectorAll(\'[data-testid="home-target-rail"] > button\')).map((el) => el.getAttribute("data-testid"))'
      );
    const initialRailOrder = await readRailOrder();
    assert.deepEqual(
      initialRailOrder.slice(0, 4),
      ["home-target-auto", "home-target-antigravity", "home-target-codex", "home-target-workbuddy"],
      `expected WorkBuddy at Slot #3 in Home primary pill bar, got: ${JSON.stringify(initialRailOrder)}`
    );
    await driver.click("home-target-auto");
    await driver.waitExpr(
      'document.querySelector(\'[data-testid="home-target-auto"]\')?.getAttribute("aria-pressed") === "true"'
    );
    assert.equal((await getBackendState()).routingMode, "auto_follow", "home-target-auto must switch to auto_follow");
    await driver.click("home-target-workbuddy");
    await driver.waitExpr(
      'document.querySelector(\'[data-testid="home-target-workbuddy"]\')?.getAttribute("aria-pressed") === "true"'
    );
    assert.deepEqual(
      await readRailOrder(),
      initialRailOrder,
      "clicking home-target-workbuddy must NOT reorder or teleport visible Home pills"
    );
    const workbuddyLocked = await getBackendState();
    assert.equal(workbuddyLocked.routingMode, "locked", "clicking home-target-workbuddy must switch to locked");
    assert.equal(
      workbuddyLocked.activeTargetId,
      "workbuddy",
      "clicking home-target-workbuddy must lock activeTargetId to workbuddy"
    );
    await driver.click("home-target-codex");
    await driver.waitExpr(
      'document.querySelector(\'[data-testid="home-target-codex"]\')?.getAttribute("aria-pressed") === "true"'
    );
    assert.deepEqual(
      await readRailOrder(),
      initialRailOrder,
      "clicking home-target-codex must NOT reorder or teleport visible Home pills"
    );
    const codexLocked = await getBackendState();
    assert.equal(codexLocked.routingMode, "locked", "clicking home-target-codex must switch to locked");
    assert.equal(codexLocked.activeTargetId, "codex", "clicking home-target-codex must lock activeTargetId to codex");

    // Floating overflow popover above `···` (`home-target-more-menu`) + overflow selection morphing 4th pill only.
    await driver.waitVisible("home-target-more");
    await driver.click("home-target-more");
    await driver.waitVisible("home-target-more-menu");
    const popoverAboveTrigger = await driver.evalExpr(`(() => {
      const btn = document.querySelector('[data-testid="home-target-more"]')?.getBoundingClientRect();
      const menu = document.querySelector('[data-testid="home-target-more-menu"]')?.getBoundingClientRect();
      return !!btn && !!menu && menu.bottom <= btn.top + 2;
    })()`);
    assert.equal(popoverAboveTrigger, true, "home-target-more-menu must open cleanly above home-target-more");
    await driver.click("home-target-t3-code");
    await driver.waitHiddenOrDetached("home-target-more-menu");
    const t3Locked = await getBackendState();
    assert.equal(t3Locked.routingMode, "locked", "selecting overflow t3-code must switch to locked");
    assert.equal(t3Locked.activeTargetId, "t3-code", "selecting overflow t3-code must lock activeTargetId to t3-code");
    assert.deepEqual(
      await readRailOrder(),
      initialRailOrder,
      "locking an overflow target must NOT shift the first 3 stationary Home pills"
    );
    const morphedMoreText = await driver.innerText("home-target-more");
    assert.match(morphedMoreText, /T3 Code/, `expected home-target-more to morph to T3 Code, got: ${morphedMoreText}`);

    await driver.click("home-target-antigravity");
    await driver.waitExpr(
      'document.querySelector(\'[data-testid="home-target-antigravity"]\')?.getAttribute("aria-pressed") === "true"'
    );
    const agLocked = await getBackendState();
    assert.equal(agLocked.activeTargetId, "antigravity", "clicking home-target-antigravity must restore antigravity lock");
    assert.equal(
      (agLocked.activities || []).length,
      beforeRailActivities,
      "clicking items in home-target-rail or overflow popover must NOT launch external OS windows"
    );
    await driver.click("sidebar-toggle-btn");
    await driver.waitVisible("sidebar-expand-btn");
    await driver.click("sidebar-expand-btn");
    await driver.waitVisible("meso-sidebar");
    await driver.click("nav-home");
    await driver.waitVisible("home-view");

    // 3. Settings Mode Sidebar + Theme, WindowStyle, HideDockOnClose, & Global Foreground AutoJumpOnKey preferences.
    await driver.click("open-settings-btn");
    await driver.waitVisible("settings-view");
    await driver.waitVisible("settings-back-btn");

    await driver.click("theme-light");
    await driver.waitExpr('document.documentElement.dataset.theme === "light"');

    // Global Foreground Mode (`settings-auto-jump-switch`): default false -> toggle true -> persist -> restore false.
    await driver.waitVisible("settings-auto-jump-switch");
    assert.equal((await getBackendState()).autoJumpOnKey, false, "autoJumpOnKey must default to false");
    await driver.setChecked("settings-auto-jump-switch", true);
    await driver.waitExpr(
      'document.querySelector(\'[data-testid="settings-auto-jump-switch"]\')?.checked === true'
    );
    assert.equal((await getBackendState()).autoJumpOnKey, true, "backend autoJumpOnKey must persist true");
    await driver.setChecked("settings-auto-jump-switch", false);
    await driver.waitExpr(
      'document.querySelector(\'[data-testid="settings-auto-jump-switch"]\')?.checked === false'
    );
    assert.equal((await getBackendState()).autoJumpOnKey, false, "backend autoJumpOnKey must restore false");

    await driver.click("window-style-glass");
    await driver.waitExpr('document.documentElement.dataset.windowStyle === "glass"');
    assert.equal((await getBackendState()).windowStyle, "glass", "backend windowStyle must persist glass");
    await driver.click("window-style-translucent");
    await driver.waitExpr('document.documentElement.dataset.windowStyle === "translucent"');
    await driver.click("window-style-solid");
    await driver.waitExpr('document.documentElement.dataset.windowStyle === "solid"');

    await driver.setChecked("settings-hide-dock-switch", true);
    await driver.waitExpr(
      'document.querySelector(\'[data-testid="settings-hide-dock-switch"]\')?.checked === true'
    );
    assert.equal((await getBackendState()).hideDockOnClose, true, "backend hideDockOnClose must persist true");
    await driver.setChecked("settings-hide-dock-switch", false);
    await driver.waitExpr(
      'document.querySelector(\'[data-testid="settings-hide-dock-switch"]\')?.checked === false'
    );

    // Switch to Dark Mode and capture clean Home Dark + Device Studio Dark.
    await driver.click("theme-dark");
    await driver.waitExpr('document.documentElement.dataset.theme === "dark"');
    await driver.click("settings-back-btn");
    await driver.waitVisible("home-view");
    if (screenshotDir) {
      await driver.waitHiddenOrDetached("studio-toast");
      await driver.sleep(160);
      await driver.screenshot(path.join(screenshotDir, "home-dark.png"));
    }

    // 4. Device Studio (`nav-device`): Knob-first physical order (`knob` default), dynamic
    //    `layer-switch-hint`, Live HTTP Hook dynamic key previews, 100% safe virtual preview,
    //    and explicit opt-in Inspector real trigger.
    await driver.click("nav-device");
    await driver.waitVisible("device-studio-view");
    await driver.waitVisible("vibe-key-deck");
    await driver.waitVisible("knob-double-press-select");
    await driver.waitVisible("layer-switch-hint");
    const layerSwitchHint = await driver.innerText("layer-switch-hint");
    assert.match(
      layerSwitchHint,
      /长按旋钮切模式/,
      `expected layer-switch-hint to show 长按旋钮切模式 on classic default, got: ${layerSwitchHint}`
    );
    const defaultBackendState = await getBackendState();
    assert.equal(defaultBackendState.keymapPreset, "classic_three_layer", "default preset must remain classic_three_layer");
    assert.equal((defaultBackendState.layers || []).length, 3, "default classic_three_layer preset must have 3 layers");
    assert.equal((defaultBackendState.keymapPresets || []).filter((p) => p.builtin).length, 6, "backend must expose 6 built-in presets");
    if (screenshotDir) {
      await driver.sleep(160);
      await driver.screenshot(path.join(screenshotDir, "device-studio-dark.png"));
    }

    const key2Initial = await driver.innerText("deck-key-2-label");
    assert.match(key2Initial, /发送消息/, `expected Key 2 (deck-key-2-label) to show 发送消息 while idle, got: ${key2Initial}`);

    const hookRes = await fetch(`${hookUrl}/v1/hook/antigravity`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ hookEventName: "PermissionRequest", detail: "E2E 等待批准" }),
    });
    assert.equal(hookRes.status, 200, "hook POST must return 200");

    await driver.waitExpr(
      '(document.querySelector(\'[data-testid="deck-key-2-label"]\')?.textContent || "").includes("批准操作")'
    );
    const key3Approval = await driver.innerText("deck-key-3-label");
    assert.match(
      key3Approval,
      /拒绝操作/,
      `expected Key 3 (deck-key-3-label) to show 拒绝操作 on PermissionRequest in classic default, got: ${key3Approval}`
    );

    const beforePreviewCount = ((await getBackendState()).activities || []).length;
    await driver.click("deck-knob-press");
    await driver.waitVisible("deck-virtual-preview");
    await driver.sleep(120);
    assert.equal(
      ((await getBackendState()).activities || []).length,
      beforePreviewCount,
      "clicking deck-knob-press must only show virtual preview, not execute real action"
    );

    // Knob Double-Click inspector control (`knob-double-press-select`), virtual preview (`deck-knob-double`),
    // and opt-in real trigger disablement when set to `none`, restored by Reset Layer.
    await driver.waitVisible("knob-double-press-select");
    await driver.waitExpr(
      'document.querySelector(\'[data-testid="knob-double-press-select"]\')?.getAttribute("data-value") === "next_session"'
    );
    if (screenshotDir) {
      await driver.sleep(160);
      await driver.screenshot(path.join(screenshotDir, "device-studio-knob-dark.png"));
    }
    await driver.click("deck-knob-double");
    await driver.waitVisible("deck-virtual-preview");
    await driver.sleep(100);
    assert.equal(
      ((await getBackendState()).activities || []).length,
      beforePreviewCount,
      "clicking deck-knob-double must only show virtual preview, not execute real action"
    );
    await driver.selectMacOption("knob-double-press-select", "none");
    await driver.waitExpr(
      'document.querySelector(\'[data-testid="knob-double-press-select"]\')?.getAttribute("data-value") === "none"'
    );
    const doubleBtnDisabled = await driver.evalExpr(
      'Boolean(document.querySelector(\'[data-testid="inspector-test-knob-double"]\')?.disabled)'
    );
    assert.equal(doubleBtnDisabled, true, "inspector-test-knob-double must be disabled when doublePress=none");
    await driver.click("reset-layer-btn");
    await driver.waitExpr(
      'document.querySelector(\'[data-testid="knob-double-press-select"]\')?.getAttribute("data-value") === "next_session"'
    );

    await driver.click("deck-key-2");
    await driver.waitVisible("deck-virtual-preview");
    await driver.sleep(120);
    assert.equal(
      ((await getBackendState()).activities || []).length,
      beforePreviewCount,
      "clicking deck-key-2 must only select + show virtual preview, not execute real action"
    );

    // Explicit opt-in real execution from Inspector -> smart_confirm resolves to approve!
    await driver.click("inspector-test-short");
    await driver.waitExpr('true');
    {
      const deadline = Date.now() + 8000;
      let sawApprove = false;
      while (Date.now() < deadline) {
        const st = await getBackendState();
        if ((st.activities || []).some((a) => String(a.actionLabel || a.message || "").includes("批准"))) {
          sawApprove = true;
          break;
        }
        await driver.sleep(80);
      }
      assert.equal(sawApprove, true, "explicit inspector-test-short must execute real approve action");
    }

    // 5. Push-to-Talk: holding deck-key-1 on stage is safe virtual preview (no topbar-ptt-badge);
    //    holding explicit inspector-test-ptt-hold fires real backend PTT!
    await driver.pointerDown("deck-key-1");
    await driver.waitVisible("deck-virtual-preview");
    await driver.sleep(100);
    assert.equal(await driver.count("topbar-ptt-badge"), 0, "holding deck-key-1 on stage must NOT fire real PTT");
    await driver.pointerUp("deck-key-1");

    await driver.waitVisible("inspector-test-ptt-hold");
    await driver.pointerDown("inspector-test-ptt-hold");
    await driver.waitVisible("topbar-ptt-badge");
    await driver.pointerUp("inspector-test-ptt-hold");
    await driver.waitHiddenOrDetached("topbar-ptt-badge");

    // 6. Layer switching (`layer-tab-0..2`) on classic default & real Key 2 mutation + Reset Default Layer assertion.
    await driver.click("layer-tab-1");
    await driver.waitExpr(
      '(document.querySelector(\'[data-testid="deck-key-1-label"]\')?.textContent || "").includes("Antigravity")'
    );
    await driver.click("layer-tab-2");
    await driver.waitExpr(
      '(document.querySelector(\'[data-testid="deck-key-1-label"]\')?.textContent || "").includes("侧边栏")'
    );
    await driver.click("layer-tab-0");
    await driver.waitExpr(
      '(document.querySelector(\'[data-testid="deck-key-2-label"]\')?.textContent || "").includes("发送消息")'
    );

    // Select Key 2, verify classic default double=none, mutate via MacSelect,
    // verify unified 按一次/按两次/长按 copy, `deck-key-2-double` callout + `studio-last-event`,
    // then reset layer back to classic default!
    await driver.click("deck-key-2");
    await driver.waitVisible("studio-last-event");
    await driver.waitVisible("key-double-select");
    const studioViewText = await driver.innerText("device-studio-view");
    assert.ok(
      studioViewText.includes("按一次") && studioViewText.includes("按两次") && studioViewText.includes("长按"),
      "Key 2 inspector must display unified 按一次 / 按两次 / 长按 labels"
    );
    await driver.waitExpr(
      'document.querySelector(\'[data-testid="key-double-select"]\')?.getAttribute("data-value") === "none"'
    );
    await driver.selectMacOption("key-double-select", "new_chat");
    await driver.waitExpr(
      'document.querySelector(\'[data-testid="key-double-select"]\')?.getAttribute("data-value") === "new_chat"'
    );
    await driver.waitVisible("deck-key-2-double");
    const key2DoubleCallout = await driver.innerText("deck-key-2-double");
    assert.match(
      key2DoubleCallout,
      /双击/,
      `expected deck-key-2-double callout to display 双击, got: ${key2DoubleCallout}`
    );
    assert.equal(
      (await getBackendState()).layers?.[0]?.keys?.[1]?.double,
      "new_chat",
      "Key 2 double-press binding must persist new_chat"
    );
    if (screenshotDir) {
      await driver.sleep(160);
      await driver.screenshot(path.join(screenshotDir, "device-studio-k2-dark.png"));
      await driver.screenshot(path.join(screenshotDir, "studio-k2-double-dark.png"));
    }
    await driver.waitExpr(
      'document.querySelector(\'[data-testid="keymap-short-select"]\')?.getAttribute("data-value") === "smart_confirm"'
    );
    await driver.selectMacOption("keymap-short-select", "command_palette");
    await driver.waitExpr(
      'document.querySelector(\'[data-testid="keymap-short-select"]\')?.getAttribute("data-value") === "command_palette"'
    );
    await driver.click("reset-layer-btn");
    await driver.waitExpr(
      'document.querySelector(\'[data-testid="keymap-short-select"]\')?.getAttribute("data-value") === "smart_confirm"'
    );
    await driver.waitExpr(
      'document.querySelector(\'[data-testid="key-double-select"]\')?.getAttribute("data-value") === "none"'
    );

    // 7. Recipes Clean Bento 6-Preset Library + K3 Mode-Switch / Review / Dual-Mode + Custom Preset Save/Export/Delete/Import.
    await driver.click("nav-recipes");
    await driver.waitVisible("recipes-view");
    await driver.waitVisible("recipes-active-card");
    await driver.waitVisible("recipes-presets-group");
    for (const presetId of [
      "classic_three_layer",
      "k3_mode_switch",
      "k3_dual_mode",
      "vibe_coding_review",
      "voice_dictation_first",
      "multi_agent_commander",
    ]) {
      await driver.waitVisible(`preset-card-${presetId}`);
    }
    await driver.waitVisible("recipes-switch-hint");
    await driver.waitVisible("recipe-layer-0");
    await driver.waitVisible("recipes-key-strip");
    await driver.waitVisible("recipes-smart-scenarios");
    const recipesText = await driver.innerText("recipes-view");
    assert.ok(
      !recipesText.includes("push_to_talk") && !recipesText.includes("approve") && !recipesText.includes("reject"),
      `RecipesView must not leak raw enum strings, got: ${recipesText}`
    );
    const recipesScrollable880 = await driver.evalExpr(
      '(() => { const el = document.querySelector(\'[data-testid="recipes-view"]\'); return el ? el.scrollHeight > el.clientHeight + 2 : false; })()'
    );
    assert.equal(recipesScrollable880, false, "decluttered RecipesView must fit cleanly inside 880x620 with zero vertical scrollbars");
    if (screenshotDir) {
      await driver.waitHiddenOrDetached("studio-toast");
      await driver.sleep(160);
      await driver.screenshot(path.join(screenshotDir, "recipes-clean-dark.png"));
    }

    // 7a. Switch to `k3_mode_switch` by clicking Bento card -> verify `按 K3 切模式`, K2 double=smart_cancel, K3 switches to 会话切换!
    await driver.click("preset-card-k3_mode_switch");
    await driver.waitExpr(
      '(document.querySelector(\'[data-testid="recipes-switch-hint"]\')?.textContent || "").includes("按 K3 切模式")'
    );
    const k3SmartText = await driver.innerText("recipes-smart-scenarios");
    assert.ok(
      k3SmartText.includes("K2 单击批准 · 双击拒绝") && k3SmartText.includes("K2 单击发送 · 双击取消"),
      `expected recipes-smart-scenarios to reflect K2 double-tap cancel, got: ${k3SmartText}`
    );
    const k3ModeState = await getBackendState();
    assert.equal(k3ModeState.keymapPreset, "k3_mode_switch", "applying k3_mode_switch must update keymapPreset");
    assert.equal((k3ModeState.layers || []).length, 3, "k3_mode_switch must have 3 layers");
    assert.equal(k3ModeState.layers?.[0]?.keys?.[1]?.double, "smart_cancel", "k3_mode_switch K2 double must be smart_cancel");
    assert.equal(k3ModeState.layers?.[0]?.keys?.[2]?.short, "next_layer", "k3_mode_switch K3 short must be next_layer");

    await driver.click("nav-device");
    await driver.waitVisible("device-studio-view");
    await driver.waitVisible("studio-save-preset-btn");
    await driver.click("deck-key-3");
    await driver.waitVisible("inspector-test-short");
    await driver.click("inspector-test-short");
    await driver.waitExpr(
      '(document.querySelector(\'[data-testid="deck-knob-mode-label"]\')?.textContent || "").includes("上下会话")'
    );
    const k3AfterPress = await getBackendState();
    assert.equal(k3AfterPress.activeLayer, 1, "pressing K3 in k3_mode_switch must switch activeLayer to 1 (会话切换)");
    assert.equal(k3AfterPress.layers?.[1]?.knob?.cw, "next_session", "会话切换 knob CW must be next_session");
    assert.equal(k3AfterPress.layers?.[1]?.knob?.ccw, "prev_session", "会话切换 knob CCW must be prev_session");

    // 7b. Switch to `vibe_coding_review` and `k3_dual_mode` -> verify 2-layer dynamic rendering cleanly!
    await driver.selectMacOption("studio-preset-select", "vibe_coding_review");
    await driver.waitHiddenOrDetached("layer-tab-2");
    assert.equal((await getBackendState()).layers?.length, 2, "vibe_coding_review must have 2 layers");

    await driver.selectMacOption("studio-preset-select", "k3_dual_mode");
    await driver.waitHiddenOrDetached("layer-tab-2");
    const dualState = await getBackendState();
    assert.equal(dualState.keymapPreset, "k3_dual_mode", "applying k3_dual_mode must update keymapPreset");
    assert.equal((dualState.layers || []).length, 2, "k3_dual_mode must have exactly 2 layers");
    assert.deepEqual(
      (dualState.layers || []).map((l) => l.name.replace(/^Layer\s*\d+\s*[:：]\s*/i, "")),
      ["对话滚动", "会话切换"],
      "k3_dual_mode layers must be 对话滚动 / 会话切换"
    );

    // 7c. Custom Preset Lifecycle via Clean Popovers: Customize K3 Long -> Save (`我的测试方案`) -> Export JSON -> Delete -> Re-Import (`applyNow=true`)!
    await driver.click("deck-key-3");
    await driver.waitVisible("keymap-long-select");
    await driver.selectMacOption("keymap-long-select", "command_palette");
    await driver.waitExpr(
      'document.querySelector(\'[data-testid="keymap-long-select"]\')?.getAttribute("data-value") === "command_palette"'
    );

    await driver.click("nav-recipes");
    await driver.waitVisible("recipes-view");
    await driver.waitVisible("recipes-custom-badge");
    await driver.click("preset-save-current-btn");
    await driver.waitVisible("preset-save-modal");
    await driver.fill("preset-name-input", "我的测试方案");
    await driver.fill("preset-desc-input", "E2E 验证自定义方案");
    await driver.click("preset-save-submit");
    await driver.waitHiddenOrDetached("preset-save-modal");

    // Switch to `我的` tab and verify saved custom preset card renders
    await driver.click("preset-filter-custom");
    await driver.waitVisible("recipes-custom-presets-group");
    const afterSaveState = await getBackendState();
    const savedCustom = (afterSaveState.keymapPresets || []).find(
      (p) => p.name === "我的测试方案" && p.builtin === false
    );
    assert.ok(savedCustom, "saved custom preset 我的测试方案 must appear in keymapPresets with builtin=false");
    await driver.waitVisible(`preset-card-${savedCustom.id}`);

    // Export custom preset via card `···` popover -> modal and read JSON payload
    await driver.click(`preset-menu-${savedCustom.id}`);
    await driver.waitVisible(`preset-export-${savedCustom.id}`);
    await driver.click(`preset-export-${savedCustom.id}`);
    await driver.waitVisible("preset-export-modal");
    const exportedPresetText = await driver.inputValue("preset-export-textarea");
    assert.ok(
      exportedPresetText.includes("keymote.keymap-preset/v1") && exportedPresetText.includes("我的测试方案"),
      `exported preset JSON must include schema and name, got: ${exportedPresetText}`
    );
    await driver.click("preset-export-close-btn");
    await driver.waitHiddenOrDetached("preset-export-modal");

    // Delete custom preset via card `···` popover
    await driver.click(`preset-menu-${savedCustom.id}`);
    await driver.waitVisible(`preset-delete-${savedCustom.id}`);
    await driver.click(`preset-delete-${savedCustom.id}`);
    await driver.waitHiddenOrDetached(`preset-card-${savedCustom.id}`);
    const afterDeleteState = await getBackendState();
    assert.equal(
      (afterDeleteState.keymapPresets || []).some((p) => p.id === savedCustom.id),
      false,
      "deleting custom preset must remove it from backend keymapPresets"
    );

    // Re-import exported JSON via top `···` popover -> `preset-import-btn` with applyNow=true
    await driver.click("preset-more-btn");
    await driver.waitVisible("preset-import-btn");
    await driver.click("preset-import-btn");
    await driver.waitVisible("preset-import-modal");
    await driver.fill("preset-import-textarea", exportedPresetText);
    await driver.click("preset-import-submit");
    await driver.waitHiddenOrDetached("preset-import-modal");

    const afterImportState = await getBackendState();
    const importedCustom = (afterImportState.keymapPresets || []).find(
      (p) => p.name === "我的测试方案" && p.builtin === false
    );
    assert.ok(importedCustom, "re-imported custom preset must be restored in keymapPresets");
    assert.equal(
      afterImportState.keymapPreset,
      importedCustom.id,
      "importing with applyNow=true must immediately activate the imported custom preset"
    );
    await driver.waitVisible(`preset-card-${importedCustom.id}`);

    // Restore `classic_three_layer` (Layer 0) via Built-In tab
    await driver.click("preset-filter-builtin");
    await driver.waitVisible("preset-card-classic_three_layer");
    await driver.click("preset-card-classic_three_layer");
    await driver.waitExpr(
      '(document.querySelector(\'[data-testid="recipes-switch-hint"]\')?.textContent || "").includes("长按旋钮切模式")'
    );
    await driver.click("recipe-layer-0");
    await driver.waitExpr(
      'document.querySelector(\'[data-testid="recipe-layer-0"]\')?.getAttribute("aria-pressed") === "true"'
    );
    await driver.click("nav-stats");
    await driver.waitVisible("stats-view");
    await driver.waitVisible("activity-feed");
    const statsText = await driver.innerText("activity-feed");
    assert.match(statsText, /批准/, `expected stats activity-feed to display 批准, got: ${statsText}`);
    const statsBeforeClear = await getBackendState();
    assert.ok(
      (statsBeforeClear.usageStats?.todayTaps || 0) >= 2 && (statsBeforeClear.usageStats?.totalActions || 0) >= 2,
      `expected usageStats >= 2 before clear, got ${JSON.stringify(statsBeforeClear.usageStats)}`
    );
    await driver.click("activity-clear-btn");
    await driver.sleep(160);
    const statsAfterClear = await getBackendState();
    assert.equal(
      (statsAfterClear.activities || []).length,
      0,
      "clear-activities-btn must clear activity feed"
    );
    assert.equal(
      statsAfterClear.usageStats?.totalActions,
      statsBeforeClear.usageStats?.totalActions,
      "clearing activities must NOT reset persisted UsageStats"
    );
    await driver.click("stats-reset-btn");
    await driver.waitExpr(
      '(document.querySelector(\'[data-testid="stats-total-actions"]\')?.textContent || "").trim() === "0"'
    );
    const statsAfterReset = await getBackendState();
    assert.equal(
      statsAfterReset.usageStats?.totalActions,
      0,
      "stats-reset-btn must reset persisted UsageStats to 0"
    );

    // 8. Custom App Profile CRUD inside AppsView Hub (`nav-apps` -> `add-custom-app-btn` -> delete).
    await driver.click("nav-apps");
    await driver.waitVisible("apps-view");
    await driver.click("add-custom-app-btn");
    await driver.waitVisible("custom-profile-modal");
    await driver.fill("custom-app-name", "Qoder E2E");
    await driver.fill("custom-app-bundle-id", "com.qoder.e2e");
    await driver.click("custom-app-submit");
    await driver.waitVisible("app-profile-view");
    await driver.click("nav-apps");
    await driver.waitVisible("apps-view");
    await driver.waitVisible("app-row-qoder-e2e");
    await driver.click("app-row-qoder-e2e");
    await driver.waitVisible("app-profile-view");
    await driver.click("app-delete-custom-btn");
    await driver.waitVisible("apps-view");
    await driver.waitHiddenOrDetached("app-row-qoder-e2e");

    // 9. Settings tabs: Integrations (Hook toggle), Permissions (1-Click Self-Check),
    //    Data (Reduced Motion + Config Export/Import round-trip), Device (Disconnect/Reconnect).
    await driver.click("open-settings-btn");
    await driver.waitVisible("settings-view");

    await driver.click("settings-tab-integrations");
    await driver.waitVisible("settings-enabled-targets-card");
    await driver.setChecked("settings-target-enabled-codex", false);
    await driver.waitExpr(
      'document.querySelector(\'[data-testid="settings-target-enabled-codex"]\')?.checked === false'
    );
    assert.equal(
      ((await getBackendState()).targets || []).find((t) => t.id === "codex")?.enabled,
      false,
      "disabling Codex in Settings > AI 集成 must persist enabled=false"
    );
    await driver.setChecked("settings-target-enabled-codex", true);
    await driver.waitExpr(
      'document.querySelector(\'[data-testid="settings-target-enabled-codex"]\')?.checked === true'
    );
    assert.equal(
      ((await getBackendState()).targets || []).find((t) => t.id === "codex")?.enabled,
      true,
      "re-enabling Codex in Settings > AI 集成 must persist enabled=true"
    );
    await driver.waitVisible("hook-row-antigravity");
    await driver.setChecked("hook-toggle-antigravity", true);
    await driver.waitExpr(
      'document.querySelector(\'[data-testid="hook-toggle-antigravity"]\')?.checked === true'
    );

    await driver.click("settings-tab-permissions");
    await driver.waitVisible("permission-guide-panel");
    assert.equal(await driver.count("guide-reinstall-stepper"), 0, "guide-reinstall-stepper must be collapsed by default");
    await driver.click("guide-reinstall-toggle");
    await driver.waitVisible("guide-reinstall-stepper");
    await driver.click("guide-reinstall-toggle");
    await driver.waitHiddenOrDetached("guide-reinstall-stepper");
    await driver.click("run-selfcheck-btn");
    await driver.waitVisible("selfcheck-report");
    const selfCheckText = await driver.innerText("selfcheck-report");
    assert.ok(
      !selfCheckText.includes("µs") &&
        !selfCheckText.includes("com.bytedance") &&
        !selfCheckText.includes("127.0.0.1") &&
        !selfCheckText.includes("辅助功能权限") &&
        !selfCheckText.includes("输入监控权限"),
      `Settings > Permissions selfcheck-report must show clean human-readable rows without µs/raw IDs/duplicate permissions, got: ${selfCheckText}`
    );

    await driver.click("settings-tab-general");
    await driver.setChecked("settings-reduced-motion-switch", true);
    await driver.waitExpr('document.documentElement.dataset.reducedMotion === "true"');

    await driver.click("settings-tab-data");
    await driver.click("export-config-btn");
    await driver.waitVisible("config-json-textarea");
    await driver.waitExpr(
      '(document.querySelector(\'[data-testid="config-json-textarea"]\')?.value || "").includes("reducedMotion")'
    );
    const exportedJson = await driver.inputValue("config-json-textarea");
    assert.ok(exportedJson.includes('"reducedMotion": true'), "exported config JSON must include reducedMotion=true");

    await driver.click("settings-tab-general");
    await driver.setChecked("settings-reduced-motion-switch", false);
    await driver.waitExpr('document.documentElement.dataset.reducedMotion === "false"');

    await driver.click("settings-tab-data");
    await driver.fill("config-json-textarea", exportedJson);
    await driver.click("import-config-btn");
    await driver.waitExpr('document.documentElement.dataset.reducedMotion === "true"');

    await driver.click("settings-tab-device");
    await driver.waitVisible("settings-gesture-feel-card");
    await driver.selectMacOption("hw-scroll-step-select", "5");
    await driver.waitExpr(
      'document.querySelector(\'[data-testid="hw-scroll-step-select"]\')?.getAttribute("data-value") === "5"'
    );
    await driver.setChecked("hw-natural-scroll-switch", true);
    {
      const deadline = Date.now() + 8000;
      let persisted = false;
      while (Date.now() < deadline) {
        const feelState = await getBackendState();
        if (
          feelState.device.settings.scrollStep === 5 &&
          feelState.device.settings.naturalScroll === true
        ) {
          persisted = true;
          break;
        }
        await driver.sleep(80);
      }
      assert.equal(persisted, true, "scrollStep=5 and naturalScroll=true must persist");
    }
    await driver.selectMacOption("hw-scroll-step-select", "3");
    await driver.setChecked("hw-natural-scroll-switch", false);
    {
      const deadline = Date.now() + 8000;
      let restored = false;
      while (Date.now() < deadline) {
        const feelState = await getBackendState();
        if (
          feelState.device.settings.scrollStep === 3 &&
          !feelState.device.settings.naturalScroll
        ) {
          restored = true;
          break;
        }
        await driver.sleep(80);
      }
      assert.equal(restored, true, "scrollStep=3 and naturalScroll=false must restore");
    }
    await driver.click("hw-save-btn");
    await driver.click("device-disconnect-btn");
    {
      const deadline = Date.now() + 8000;
      let disconnected = false;
      while (Date.now() < deadline) {
        if (!(await getBackendState()).device.connected) {
          disconnected = true;
          break;
        }
        await driver.sleep(80);
      }
      assert.equal(disconnected, true, "device-disconnect-btn must disconnect virtual AU05");
    }
    await driver.click("device-reconnect-btn");
    {
      const deadline = Date.now() + 8000;
      let reconnected = false;
      while (Date.now() < deadline) {
        if ((await getBackendState()).device.connected) {
          reconnected = true;
          break;
        }
        await driver.sleep(80);
      }
      assert.equal(reconnected, true, "device-reconnect-btn must reconnect virtual AU05");
    }

    // 10. Proportional viewport checks across Min (780x550), Default (880x620), and Max (1080x760).
    //     Verifies zero horizontal overflow, zero vertical scroll on HomeView, sidebar footer in view,
    //     and strictly monotonic upward scaling of the AU05 Hero chassis height across sizes.
    const measureHomeHeroHeight = async () => {
      await driver.click("nav-home");
      await driver.waitVisible("home-au05-hero");
      await driver.sleep(180);
      const metrics = await driver.evalExpr(`(() => {
        const hero = document.querySelector('[data-testid="home-au05-hero"] .au05-chassis');
        const view = document.querySelector('[data-testid="home-view"]');
        const footer = document.querySelector('[data-testid="open-settings-btn"]');
        return {
          heroH: hero ? Math.round(hero.getBoundingClientRect().height * 10) / 10 : 0,
          overflowX: document.documentElement.scrollWidth > window.innerWidth,
          homeScrollY: view ? view.scrollHeight > view.clientHeight + 2 : false,
          footerOk: !!footer && footer.getBoundingClientRect().bottom <= window.innerHeight,
        };
      })()`);
      assert.equal(metrics.overflowX, false, "unexpected horizontal overflow on HomeView");
      assert.equal(metrics.homeScrollY, false, "unexpected vertical scrollbar on HomeView");
      assert.equal(metrics.footerOk, true, "sidebar footer clipped below viewport on HomeView");
      return metrics.heroH;
    };

    // Switch back to Light theme so proportional Home, Apps Hub & Permission Guide screenshots are spotless.
    await driver.click("settings-tab-general");
    await driver.click("theme-light");
    await driver.waitExpr('document.documentElement.dataset.theme === "light"');
    if (screenshotDir) {
      await driver.waitHiddenOrDetached("studio-toast");
      await driver.click("settings-tab-permissions");
      await driver.waitVisible("permission-guide-panel");
      await driver.sleep(160);
      await driver.screenshot(path.join(screenshotDir, "settings-permissions-light.png"));
      await driver.click("guide-reinstall-toggle");
      await driver.waitVisible("guide-reinstall-stepper");
      await driver.sleep(220);
      await driver.screenshot(path.join(screenshotDir, "permission-guide-light.png"));
      await driver.click("settings-tab-about");
      await driver.sleep(160);
      await driver.screenshot(path.join(screenshotDir, "keymote-about-light.png"));
    }
    await driver.click("settings-back-btn");

    // 9b. Apps Hub Light screenshot + WorkBuddy AppProfileView verified shortcuts check
    //     + Click-to-Record Per-App Shortcut & Reset on Antigravity.
    await driver.click("nav-apps");
    await driver.waitVisible("apps-view");
    await driver.waitVisible("app-row-workbuddy");
    if (screenshotDir) {
      await driver.waitHiddenOrDetached("studio-toast");
      await driver.sleep(160);
      await driver.screenshot(path.join(screenshotDir, "apps-hub-light.png"));
      await driver.screenshot(path.join(screenshotDir, "workbuddy-apps-light.png"));
    }

    // Verify WorkBuddy AppProfileView renders verified macOS shortcuts cleanly.
    await driver.click("app-row-workbuddy");
    await driver.waitVisible("app-profile-view");
    const wbTitle = await driver.innerText("app-profile-name");
    assert.match(wbTitle, /WorkBuddy/, `expected WorkBuddy AppProfileView, got: ${wbTitle}`);
    const wbShortcutExpectations = [
      ["voice_toggle", ["⌘", "D"]],
      ["new_chat", ["⌘", "N"]],
      ["prev_session", ["⌘", "["]],
      ["next_session", ["⌘", "]"]],
      ["quick_switcher", ["⌘", "K"]],
      ["toggle_sidebar", ["⌘", "B"]],
      ["toggle_diff", ["⌘", "⇧", "B"]],
    ];
    for (const [actId, tokens] of wbShortcutExpectations) {
      await driver.waitVisible(`shortcut-record-${actId}`);
      const txt = await driver.innerText(`shortcut-record-${actId}`);
      for (const tok of tokens) {
        assert.ok(
          txt.includes(tok),
          `expected WorkBuddy ${actId} shortcut to include ${tok}, got: ${txt}`
        );
      }
    }
    if (screenshotDir) {
      await driver.waitHiddenOrDetached("studio-toast");
      await driver.sleep(160);
      await driver.screenshot(path.join(screenshotDir, "workbuddy-profile-light.png"));
    }
    await driver.click("nav-apps");
    await driver.waitVisible("apps-view");

    await driver.click("app-row-antigravity");
    await driver.waitVisible("app-profile-view");
    await driver.waitVisible("shortcut-record-next_session");
    const agDefaultNext = await driver.innerText("shortcut-record-next_session");
    assert.ok(
      agDefaultNext.includes("⌥") && agDefaultNext.includes("↓"),
      `expected Antigravity default next_session shortcut to show ⌥ ↓, got: ${agDefaultNext}`
    );
    await driver.click("shortcut-record-next_session");
    await driver.evalExpr(`(() => {
      window.dispatchEvent(new KeyboardEvent("keydown", {
        key: "]",
        code: "BracketRight",
        metaKey: true,
        shiftKey: true,
        bubbles: true,
        cancelable: true,
      }));
    })()`);
    await driver.waitVisible("shortcut-reset-next_session");
    await driver.waitVisible("app-reset-shortcuts-btn");
    assert.ok(
      ((await getBackendState()).targets || []).find((t) => t.id === "antigravity")?.overriddenActions?.includes("next_session"),
      "recorded shortcut override for antigravity.next_session must persist"
    );
    await driver.click("app-reset-shortcuts-btn");
    await driver.waitHiddenOrDetached("app-reset-shortcuts-btn");
    await driver.waitExpr(
      '(document.querySelector(\'[data-testid="shortcut-record-next_session"]\')?.innerText || "").includes("↓")'
    );

    // Default viewport (880x620)
    const heroH880 = await measureHomeHeroHeight();
    await driver.waitVisible("home-mode-pill");
    const initialModePill = await driver.innerText("home-mode-pill");
    assert.match(initialModePill, /助手/, `expected home-mode-pill to show 助手 on classic default, got: ${initialModePill}`);
    await driver.click("home-mode-pill");
    await driver.waitExpr(
      '(document.querySelector(\'[data-testid="home-mode-pill"]\')?.textContent || "").includes("切换")'
    );
    await driver.click("home-mode-pill");
    await driver.waitExpr(
      '(document.querySelector(\'[data-testid="home-mode-pill"]\')?.textContent || "").includes("工作区")'
    );
    await driver.click("home-mode-pill");
    await driver.waitExpr(
      '(document.querySelector(\'[data-testid="home-mode-pill"]\')?.textContent || "").includes("助手")'
    );
    if (screenshotDir) {
      await driver.waitHiddenOrDetached("studio-toast");
      await driver.sleep(160);
      await driver.screenshot(path.join(screenshotDir, "home-light.png"));
      await driver.screenshot(path.join(screenshotDir, "workbuddy-home-light.png"));
      await driver.click("home-target-more");
      await driver.waitVisible("home-target-more-menu");
      await driver.sleep(200);
      await driver.screenshot(path.join(screenshotDir, "home-popover-light.png"));
      await driver.click("home-target-more");
      await driver.waitHiddenOrDetached("home-target-more-menu");

      // Capture Recipes Clean 2x3 Bento Light + `我的` Tab with Open Popover Light
      await driver.click("nav-recipes");
      await driver.waitVisible("recipes-view");
      await driver.waitHiddenOrDetached("studio-toast");
      await driver.click("preset-filter-builtin");
      await driver.waitVisible("recipes-presets-group");
      await driver.sleep(160);
      await driver.screenshot(path.join(screenshotDir, "recipes-clean-light.png"));
      await driver.click("preset-filter-custom");
      await driver.waitVisible("recipes-custom-presets-group");
      await driver.waitVisible(`preset-menu-${importedCustom.id}`);
      await driver.click(`preset-menu-${importedCustom.id}`);
      await driver.waitVisible("preset-action-popover");
      await driver.sleep(180);
      await driver.screenshot(path.join(screenshotDir, "recipes-mine-light.png"));
      await driver.evalExpr('document.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true, cancelable: true }))');
      await driver.waitHiddenOrDetached("preset-action-popover");
      await driver.click("preset-filter-builtin");

      // Capture Device Studio Light with custom preset selector visible
      await driver.click("nav-device");
      await driver.waitVisible("device-studio-view");
      await driver.waitVisible("studio-preset-select");
      await driver.click("studio-preset-select");
      await driver.sleep(180);
      await driver.screenshot(path.join(screenshotDir, "studio-custom-preset-light.png"));
      await driver.evalExpr('document.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true, cancelable: true }))');
      await driver.sleep(120);
    }

    // Help popover (`?`) & QuickStart modal verification (runs in CI & local E2E).
    await driver.click("nav-home");
    await driver.waitVisible("home-view");
    await driver.click("open-selfcheck-btn");
    await driver.waitVisible("help-menu-popover");
    if (screenshotDir) {
      await driver.sleep(200);
      await driver.screenshot(path.join(screenshotDir, "help-popover-light.png"));
    }
    await driver.click("help-quickstart-btn");
    await driver.waitVisible("quickstart-modal");
    await driver.click("quickstart-close-btn");
    await driver.waitHiddenOrDetached("quickstart-modal");

    // Min viewport (780x550)
    await driver.setViewport(780, 550);
    const heroH780 = await measureHomeHeroHeight();
    for (const navId of ["nav-device", "nav-apps", "nav-recipes", "nav-stats"]) {
      await driver.click(navId);
      await driver.sleep(140);
      assert.equal(
        await driver.evalExpr("document.documentElement.scrollWidth > window.innerWidth"),
        false,
        `unexpected horizontal overflow at 780x550 on ${navId}`
      );
      assert.equal(
        await driver.evalExpr(
          '(() => { const el = document.querySelector(\'[data-testid="open-settings-btn"]\'); return !!el && el.getBoundingClientRect().bottom <= window.innerHeight; })()'
        ),
        true,
        `sidebar footer clipped below viewport at 780x550 on ${navId}`
      );
    }

    // Max viewport (1080x760)
    await driver.setViewport(1080, 760);
    const heroH1080 = await measureHomeHeroHeight();
    if (screenshotDir) await driver.screenshot(path.join(screenshotDir, "home-1080x760.png"));
    await driver.click("nav-device");
    await driver.waitVisible("device-studio-view");
    await driver.sleep(180);
    if (screenshotDir) await driver.screenshot(path.join(screenshotDir, "studio-1080x760.png"));
    assert.equal(
      await driver.evalExpr("document.documentElement.scrollWidth > window.innerWidth"),
      false,
      "unexpected horizontal overflow at 1080x760 on DeviceStudioView"
    );

    console.log(`[e2e] proportional AU05 Hero heights: 780x550=${heroH780}px, 880x620=${heroH880}px, 1080x760=${heroH1080}px`);
    assert.ok(
      heroH780 > 0 && heroH780 < heroH880 && heroH880 < heroH1080,
      `expected proportional AU05 Hero scaling 780<880<1080, got ${heroH780} / ${heroH880} / ${heroH1080}`
    );

    assert.deepEqual(consoleErrors, [], `unexpected console errors: ${consoleErrors.join("; ")}`);
    assert.deepEqual(pageErrors, [], `unexpected page errors: ${pageErrors.join("; ")}`);

    console.log(`[e2e] PASS (${driver.name}): all full-stack Keymote Meso v0.5.2 E2E checks succeeded!`);
  } catch (err) {
    console.error("[e2e] FAIL:", err);
    try {
      const stRes = await fetch(`${bridgeUrl}/api/state`, {
        headers: typeof bridgeToken === "string" ? { Authorization: `Bearer ${bridgeToken}` } : undefined,
      });
      if (stRes.ok) {
        const st = await stRes.json();
        console.error("[e2e] bridge state summary:", JSON.stringify({
          revision: st.revision,
          activeTargetId: st.activeTargetId,
          activeLayer: st.activeLayer,
          keyPreviews: st.keyPreviews,
          antigravityStatus: (st.targets || []).find((t) => t.id === "antigravity")?.status,
        }));
      }
    } catch {
      // ignore
    }
    if (goLogs.length) console.error("[e2e] go logs:\n" + goLogs.join(""));
    if (viteLogs.length) console.error("[e2e] vite logs:\n" + viteLogs.join(""));
    process.exitCode = 1;
  } finally {
    process.removeListener("SIGINT", onSignal);
    process.removeListener("SIGTERM", onSignal);
    await cleanup();
  }
}

main();

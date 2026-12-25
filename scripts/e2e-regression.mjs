#!/usr/bin/env node
/**
 * Full-stack Playwright E2E regression suite for Vibe Key Studio.
 *
 * Starts the real Go StudioService (`--headless-bridge`) with isolated temp config/hook dirs
 * and `VIBE_KEY_MOCK_MACOS=1` + `VIBE_KEY_TRANSPORT=virtual`, serves the Vue 3 frontend via
 * Vite pointed at the live HTTP+SSE bridge, and runs end-to-end UX, animation, accessibility,
 * context-smart hook, Push-to-Talk, custom profile, self-check, config export/import, and
 * hardware persistence checks at both 1120x740 and 940x640 viewports.
 *
 * Environment overrides:
 *   PLAYWRIGHT_MODULE              Path or module name for playwright/playwright-core
 *   PLAYWRIGHT_CHROMIUM_EXECUTABLE Optional Chromium/Chrome executable path
 *   E2E_SCREENSHOT_DIR             Optional directory to save verification screenshots
 */

import assert from "node:assert/strict";
import { spawn } from "node:child_process";
import fs from "node:fs";
import net from "node:net";
import os from "node:os";
import path from "node:path";
import { createRequire } from "node:module";
import { fileURLToPath } from "node:url";

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const repoRoot = path.resolve(__dirname, "..");
const require = createRequire(import.meta.url);

async function loadPlaywright() {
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
  throw new Error(
    "Playwright module not found. Install playwright (e.g. `npm i -D playwright`) or set PLAYWRIGHT_MODULE."
  );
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
    await new Promise((r) => setTimeout(r, 200));
  }
  throw new Error(`Timed out waiting for ${url}: ${lastErr}`);
}

function killTree(child) {
  if (!child || child.killed || child.exitCode !== null) return;
  try {
    child.kill("SIGTERM");
  } catch {
    // ignore
  }
}

async function main() {
  const pw = await loadPlaywright();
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
  let browser;
  const goLogs = [];
  const viteLogs = [];

  try {
    console.log(`[e2e] starting Go headless bridge on ${bridgeUrl} (hook=${hookUrl})...`);
    goProc = spawn(
      "go",
      ["run", ".", "--headless-bridge", `127.0.0.1:${bridgePort}`],
      {
        cwd: repoRoot,
        env: {
          ...process.env,
          CGO_ENABLED: "0",
          VIBE_KEY_CONFIG_DIR: path.join(tmpDir, "config"),
          VIBE_KEY_HOOK_HOME: path.join(tmpDir, "home"),
          VIBE_KEY_HOOK_PORT: String(hookPort),
          VIBE_KEY_MOCK_MACOS: "1",
          VIBE_KEY_TRANSPORT: "virtual",
        },
        stdio: ["ignore", "pipe", "pipe"],
      }
    );
    goProc.stdout.on("data", (d) => goLogs.push(d.toString()));
    goProc.stderr.on("data", (d) => goLogs.push(d.toString()));

    await waitForHttp(`${bridgeUrl}/health`, 45000);

    console.log(`[e2e] starting Vite frontend on ${appUrl}...`);
    viteProc = spawn(
      "npm",
      ["--prefix", "frontend", "run", "dev", "--", "--host", "127.0.0.1", "--port", String(vitePort), "--strictPort"],
      {
        cwd: repoRoot,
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

    const launchOpts = { headless: true };
    if (process.env.PLAYWRIGHT_CHROMIUM_EXECUTABLE) {
      launchOpts.executablePath = process.env.PLAYWRIGHT_CHROMIUM_EXECUTABLE;
    } else if (process.platform === "darwin" && fs.existsSync("/Applications/Google Chrome.app/Contents/MacOS/Google Chrome")) {
      // Fallback to system Chrome if Playwright browser cache isn't downloaded.
      try {
        browser = await pw.chromium.launch(launchOpts);
      } catch {
        launchOpts.executablePath = "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome";
      }
    }
    if (!browser) {
      browser = await pw.chromium.launch(launchOpts);
    }

    const context = await browser.newContext({ viewport: { width: 1120, height: 740 } });
    const page = await context.newPage();

    const consoleErrors = [];
    const pageErrors = [];
    page.on("console", (msg) => {
      if (msg.type() === "error") consoleErrors.push(msg.text());
    });
    page.on("pageerror", (err) => pageErrors.push(String(err)));

    await page.goto(appUrl, { waitUntil: "networkidle" });
    await page.getByTestId("vibe-key-deck").waitFor({ state: "visible" });

    // 1. Verify restrained topbar (no engineering bridge-mode pill) & no horizontal overflow at 1120x740.
    assert.equal(await page.getByTestId("bridge-mode").count(), 0, "bridge-mode engineering badge should not appear in topbar");
    const overflow1120 = await page.evaluate(() => document.documentElement.scrollWidth > window.innerWidth);
    assert.equal(overflow1120, false, "unexpected horizontal overflow at 1120x740");

    // 2. Theme switching (Light / Dark / System).
    await page.getByTestId("theme-light").click();
    await page.waitForFunction(() => document.documentElement.dataset.theme === "light");
    if (screenshotDir) await page.screenshot({ path: path.join(screenshotDir, "01-deck-light.png") });

    await page.getByTestId("theme-dark").click();
    await page.waitForFunction(() => document.documentElement.dataset.theme === "dark");
    if (screenshotDir) await page.screenshot({ path: path.join(screenshotDir, "02-deck-dark.png") });

    // 3. Live dynamic key labels on real HTTP Hook PermissionRequest -> Key 2 becomes "批准操作" & Key 3 "拒绝操作".
    const key2Initial = await page.getByTestId("deck-key-1").innerText();
    assert.match(key2Initial, /发送消息/, `expected Key 2 to show 发送消息 while idle, got: ${key2Initial}`);

    const hookRes = await fetch(`${hookUrl}/v1/hook/antigravity`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ hookEventName: "PermissionRequest", detail: "E2E 等待批准" }),
    });
    assert.equal(hookRes.status, 200, "hook POST must return 200");

    await page.waitForFunction(() => {
      const el = document.querySelector('[data-testid="deck-key-1"]');
      return el && el.textContent && el.textContent.includes("批准操作");
    });
    const key3Approval = await page.getByTestId("deck-key-2").innerText();
    assert.match(key3Approval, /拒绝操作/, `expected Key 3 to show 拒绝操作 on PermissionRequest, got: ${key3Approval}`);

    // Trigger Key 2 short press -> smart_confirm resolves to approve.
    await page.getByTestId("deck-key-1").click();

    // 4. Push-to-Talk hold/release on Key 1 + PTT config save.
    const key1 = page.getByTestId("deck-key-0");
    await key1.dispatchEvent("pointerdown");
    await page.getByTestId("topbar-ptt-badge").waitFor({ state: "visible" });
    await key1.dispatchEvent("pointerup");
    await page.getByTestId("topbar-ptt-badge").waitFor({ state: "hidden" });

    // 5. Layer switching & Reset Default Layer.
    await page.getByTestId("layer-btn-1").click();
    await page.getByTestId("layer-btn-2").click();
    await page.getByTestId("layer-btn-0").click();
    await page.getByTestId("reset-layer-btn").click();

    // 6. Targets tab: Custom profile CRUD.
    await page.getByTestId("tab-targets").click();
    await page.getByTestId("targets-grid").waitFor({ state: "visible" });
    await page.getByTestId("add-custom-app-btn").click();
    await page.getByTestId("custom-profile-modal").waitFor({ state: "visible" });
    await page.getByTestId("custom-app-name").fill("Qoder E2E");
    await page.getByTestId("custom-app-bundle-id").fill("com.qoder.e2e");
    await page.getByTestId("custom-app-submit").click();
    await page.getByTestId("target-card-qoder-e2e").waitFor({ state: "visible" });
    await page.getByTestId("target-delete-qoder-e2e").click();
    await page.getByTestId("target-card-qoder-e2e").waitFor({ state: "detached" });

    // 7. Integrations tab: 1-Click Self-Check + Hook Install.
    await page.getByTestId("tab-integrations").click();
    await page.getByTestId("self-check-card").waitFor({ state: "visible" });
    await page.getByTestId("run-self-check-btn").click();
    await page.getByTestId("self-check-results").waitFor({ state: "visible" });
    if (screenshotDir) await page.screenshot({ path: path.join(screenshotDir, "03-integrations-selfcheck.png") });

    await page.getByTestId("hook-install-antigravity").click();
    await page.waitForFunction(() => {
      const el = document.querySelector('[data-testid="hook-status-antigravity"]');
      return el && el.textContent && el.textContent.includes("已安装");
    });

    // 8. Hardware tab: Reduced Motion, Show HUD, Config Export/Import, Disconnect/Reconnect persistence.
    await page.getByTestId("tab-hardware").click();
    await page.getByTestId("experience-config-card").waitFor({ state: "visible" });

    await page.getByTestId("reduced-motion-toggle").check();
    await page.waitForFunction(() => document.documentElement.dataset.reducedMotion === "true");

    await page.getByTestId("export-config-btn").click();
    const exportedJson = await page.getByTestId("config-json-textarea").inputValue();
    assert.ok(exportedJson.includes('"reducedMotion": true'), "exported config JSON must reflect reducedMotion=true");

    await page.getByTestId("reduced-motion-toggle").uncheck();
    await page.waitForFunction(() => document.documentElement.dataset.reducedMotion === "false");

    await page.getByTestId("config-import-submit").click();
    await page.waitForFunction(() => document.documentElement.dataset.reducedMotion === "true");

    await page.getByTestId("hardware-settings-save").click();
    await page.getByTestId("hardware-disconnect-btn").click();
    await page.waitForFunction(() => {
      const el = document.querySelector('[data-testid="hardware-connection-badge"]');
      return el && el.textContent && el.textContent.includes("未连接");
    });
    await page.getByTestId("hardware-reconnect-btn").click();
    await page.waitForFunction(() => {
      const el = document.querySelector('[data-testid="hardware-connection-badge"]');
      return el && el.textContent && el.textContent.includes("已连接");
    });
    if (screenshotDir) await page.screenshot({ path: path.join(screenshotDir, "04-hardware-config.png") });

    // 9. Compact viewport check (940x640 minimum window size) across tabs.
    await page.setViewportSize({ width: 940, height: 640 });
    for (const tab of ["tab-deck", "tab-targets", "tab-integrations", "tab-hardware"]) {
      await page.getByTestId(tab).click();
      await page.waitForTimeout(120);
      const overflow940 = await page.evaluate(() => document.documentElement.scrollWidth > window.innerWidth);
      assert.equal(overflow940, false, `unexpected horizontal overflow at 940x640 on ${tab}`);
    }

    assert.deepEqual(consoleErrors, [], `unexpected console errors: ${consoleErrors.join("; ")}`);
    assert.deepEqual(pageErrors, [], `unexpected page errors: ${pageErrors.join("; ")}`);

    console.log("[e2e] PASS: all full-stack Vibe Key Studio E2E checks succeeded!");
  } catch (err) {
    console.error("[e2e] FAIL:", err);
    if (goLogs.length) console.error("[e2e] go logs:\n" + goLogs.join(""));
    if (viteLogs.length) console.error("[e2e] vite logs:\n" + viteLogs.join(""));
    process.exitCode = 1;
  } finally {
    if (browser) await browser.close().catch(() => {});
    killTree(viteProc);
    killTree(goProc);
    fs.rmSync(tmpDir, { recursive: true, force: true });
  }
}

main();

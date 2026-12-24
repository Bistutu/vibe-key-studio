<script setup lang="ts">
import { onMounted, onUnmounted, ref } from "vue";
import { studioBridge, type AppSnapshot } from "./lib/bridge";

const snapshot = ref<AppSnapshot | null>(null);
const pingResult = ref<string>("");
const errorMessage = ref<string>("");

let unsubscribe: (() => void) | null = null;

async function refresh() {
  errorMessage.value = "";
  try {
    snapshot.value = await studioBridge.getSnapshot();
  } catch (err) {
    errorMessage.value = err instanceof Error ? err.message : String(err);
  }
}

async function runPing() {
  errorMessage.value = "";
  try {
    pingResult.value = await studioBridge.ping("vibe-key");
  } catch (err) {
    errorMessage.value = err instanceof Error ? err.message : String(err);
  }
}

onMounted(async () => {
  unsubscribe = studioBridge.onStateUpdated((next) => {
    snapshot.value = next;
  });
  await refresh();
});

onUnmounted(() => {
  unsubscribe?.();
});
</script>

<template>
  <main class="min-h-screen bg-zinc-950 text-zinc-100 p-8 pt-12">
    <div class="mx-auto max-w-4xl space-y-6">
      <header class="flex items-center justify-between border-b border-zinc-800 pb-4">
        <div>
          <h1 class="text-2xl font-semibold tracking-tight">Vibe Key Studio</h1>
          <p class="text-sm text-zinc-400">
            Ulanzi AU05 controller for Antigravity, Codex, Claude &amp; T3 Code
          </p>
        </div>
        <span
          class="inline-flex items-center gap-2 rounded-full border border-zinc-800 bg-zinc-900 px-3 py-1 text-xs font-medium text-zinc-300"
          data-testid="bridge-mode"
        >
          <span class="h-2 w-2 rounded-full bg-emerald-400" />
          Bridge: {{ studioBridge.mode }}
        </span>
      </header>

      <section
        v-if="errorMessage"
        class="rounded-xl border border-red-500/30 bg-red-500/10 p-4 text-sm text-red-200"
      >
        {{ errorMessage }}
      </section>

      <section class="grid grid-cols-1 gap-4 sm:grid-cols-3">
        <div class="rounded-xl border border-zinc-800 bg-zinc-900/60 p-4">
          <div class="text-xs uppercase tracking-wider text-zinc-500">Device</div>
          <div class="mt-1 text-lg font-medium capitalize" data-testid="device-status">
            {{ snapshot?.deviceStatus ?? "loading..." }}
          </div>
        </div>
        <div class="rounded-xl border border-zinc-800 bg-zinc-900/60 p-4">
          <div class="text-xs uppercase tracking-wider text-zinc-500">Active Target</div>
          <div class="mt-1 text-lg font-medium" data-testid="active-target">
            {{ snapshot?.activeTargetId ?? "—" }}
          </div>
        </div>
        <div class="rounded-xl border border-zinc-800 bg-zinc-900/60 p-4">
          <div class="text-xs uppercase tracking-wider text-zinc-500">Runtime</div>
          <div class="mt-1 text-sm font-mono text-zinc-300">
            {{ snapshot ? `${snapshot.platform}/${snapshot.arch} · ${snapshot.goVersion}` : "—" }}
          </div>
        </div>
      </section>

      <section class="flex items-center gap-3">
        <button
          type="button"
          class="rounded-lg bg-indigo-500 px-4 py-2 text-sm font-medium text-white hover:bg-indigo-400 transition"
          @click="runPing"
        >
          Test Bridge Ping
        </button>
        <button
          type="button"
          class="rounded-lg border border-zinc-700 bg-zinc-900 px-4 py-2 text-sm font-medium text-zinc-200 hover:bg-zinc-800 transition"
          @click="refresh"
        >
          Refresh Snapshot
        </button>
        <span v-if="pingResult" class="text-sm font-mono text-emerald-400" data-testid="ping-result">
          {{ pingResult }}
        </span>
      </section>
    </div>
  </main>
</template>

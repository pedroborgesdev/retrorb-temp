#!/usr/bin/env node
/**
 * End-to-end no-recompile proof for the Declarative Provider Engine (Task 10).
 *
 * 1. Compiles the Go API binary ONCE into a temporary directory.
 * 2. Starts the compiled binary against an empty PROVIDER_MANIFEST_DIR and verifies
 *    that `pilot_roms` is NOT present in GET /api/providers or GET /api/consoles.
 * 3. Copies the pilot YAML manifest into PROVIDER_MANIFEST_DIR without rebuilding.
 * 4. Restarts the EXACT SAME compiled binary (verified by SHA-256) and verifies
 *    that `pilot_roms` IS discovered in GET /api/providers and GET /api/consoles.
 */

import assert from "node:assert/strict";
import { execFileSync, spawn } from "node:child_process";
import { createHash } from "node:crypto";
import { copyFile, mkdir, mkdtemp, readFile, rm } from "node:fs/promises";
import net from "node:net";
import os from "node:os";
import path from "node:path";
import { fileURLToPath } from "node:url";

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const repoRoot = path.resolve(__dirname, "..");
const apiDir = path.join(repoRoot, "api");
const catalogPath = path.join(repoRoot, "contexto", "consoles-definitive.json");
const pilotManifestSrc = path.join(
  apiDir,
  "internal",
  "infrastructure",
  "providers",
  "declarative",
  "testdata",
  "pilot",
  "provider.yaml",
);

async function getFreePort() {
  return new Promise((resolve, reject) => {
    const server = net.createServer();
    server.unref();
    server.on("error", reject);
    server.listen(0, "127.0.0.1", () => {
      const addr = server.address();
      server.close(() => resolve(addr.port));
    });
  });
}

async function sha256File(filePath) {
  const bytes = await readFile(filePath);
  return createHash("sha256").update(bytes).digest("hex");
}

async function waitForHealth(baseUrl, child, timeoutMs = 10000) {
  const deadline = Date.now() + timeoutMs;
  while (Date.now() < deadline) {
    if (child.exitCode !== null) {
      throw new Error(`API process exited prematurely with code ${child.exitCode}`);
    }
    try {
      const res = await fetch(`${baseUrl}/api/health`);
      if (res.ok) return;
    } catch {
      // server not ready yet
    }
    await new Promise((r) => setTimeout(r, 150));
  }
  throw new Error(`Timed out waiting for ${baseUrl}/api/health`);
}

async function stopProcess(child) {
  if (child.exitCode !== null) return;
  child.kill("SIGTERM");
  await new Promise((resolve) => {
    const timer = setTimeout(() => {
      if (child.exitCode === null) child.kill("SIGKILL");
      resolve();
    }, 5000);
    child.once("exit", () => {
      clearTimeout(timer);
      resolve();
    });
  });
}

async function runServerPhase(binaryPath, manifestDir, fn) {
  const port = await getFreePort();
  const baseUrl = `http://127.0.0.1:${port}`;
  const logs = [];
  const child = spawn(binaryPath, [], {
    cwd: repoRoot,
    env: {
      ...process.env,
      API_PORT: String(port),
      CONSOLE_CATALOG_PATH: catalogPath,
      PROVIDER_MANIFEST_DIR: manifestDir,
      TRUSTED_HOSTS: "127.0.0.1,localhost",
    },
    stdio: ["ignore", "pipe", "pipe"],
  });
  child.stdout.on("data", (chunk) => logs.push(chunk.toString()));
  child.stderr.on("data", (chunk) => logs.push(chunk.toString()));

  try {
    await waitForHealth(baseUrl, child);
    return await fn(baseUrl);
  } catch (err) {
    console.error("Server logs:\n" + logs.join(""));
    throw err;
  } finally {
    await stopProcess(child);
  }
}

async function main() {
  const tmpDir = await mkdtemp(path.join(os.tmpdir(), "retromancy-provider-e2e-"));
  const binaryName = process.platform === "win32" ? "retromancy-api.exe" : "retromancy-api";
  const binaryPath = path.join(tmpDir, binaryName);
  const manifestDir = path.join(tmpDir, "providers");

  try {
    await mkdir(manifestDir, { recursive: true });

    console.log("[e2e] Building Go API binary once...");
    execFileSync("go", ["build", "-o", binaryPath, "./cmd/server"], {
      cwd: apiDir,
      stdio: "inherit",
    });
    const hashBefore = await sha256File(binaryPath);

    console.log("[e2e] Phase 1: Starting binary with empty manifest dir...");
    await runServerPhase(binaryPath, manifestDir, async (baseUrl) => {
      const provRes = await fetch(`${baseUrl}/api/providers`);
      assert.equal(provRes.status, 200);
      const provBody = await provRes.json();
      assert.ok(Array.isArray(provBody.providers), "providers must be an array");
      assert.ok(
        !provBody.providers.some((p) => p.id === "pilot_roms"),
        "pilot_roms must not exist before adding manifest",
      );

      const conRes = await fetch(`${baseUrl}/api/consoles`);
      assert.equal(conRes.status, 200);
      const conBody = await conRes.json();
      const gba = conBody.consoles.find((c) => c.name === "Game Boy Advance");
      assert.ok(gba, "Game Boy Advance must exist in catalog");
      assert.ok(
        !gba.providers.some((p) => p.name === "pilot_roms"),
        "pilot_roms must not appear in GBA providers before adding manifest",
      );
      console.log(`[e2e] Phase 1 OK (${provBody.providers.length} built-in providers)`);
    });

    console.log("[e2e] Adding pilot YAML manifest without recompiling...");
    await copyFile(pilotManifestSrc, path.join(manifestDir, "pilot.yaml"));

    const hashAfter = await sha256File(binaryPath);
    assert.equal(hashBefore, hashAfter, "compiled binary hash must remain identical");

    console.log("[e2e] Phase 2: Restarting the exact same binary...");
    await runServerPhase(binaryPath, manifestDir, async (baseUrl) => {
      const provRes = await fetch(`${baseUrl}/api/providers`);
      assert.equal(provRes.status, 200);
      const provBody = await provRes.json();
      const pilot = provBody.providers.find((p) => p.id === "pilot_roms");
      assert.ok(pilot, "pilot_roms must be discovered after adding YAML manifest");
      assert.deepEqual(Object.keys(pilot).sort(), ["domain", "id", "label", "palette", "texture"]);
      assert.equal(pilot.label, "Pilot ROMs");
      assert.equal(pilot.domain, "pilot.example.test");
      assert.equal(pilot.palette, "green");
      assert.equal(pilot.texture, "grid");

      const conRes = await fetch(`${baseUrl}/api/consoles`);
      assert.equal(conRes.status, 200);
      const conBody = await conRes.json();
      const gba = conBody.consoles.find((c) => c.name === "Game Boy Advance");
      assert.ok(
        gba?.providers?.some((p) => p.name === "pilot_roms"),
        "pilot_roms must appear in Game Boy Advance console mappings",
      );
      const nds = conBody.consoles.find((c) => c.name === "Nintendo DS");
      assert.ok(
        nds?.providers?.some((p) => p.name === "pilot_roms"),
        "pilot_roms must appear in Nintendo DS console mappings",
      );
      console.log(`[e2e] Phase 2 OK (${provBody.providers.length} providers, pilot_roms discovered without recompile)`);
    });

    console.log("[e2e] PASS: Declarative provider runtime discovery verified with zero recompilation.");
  } finally {
    await rm(tmpDir, { recursive: true, force: true });
  }
}

main().catch((err) => {
  console.error("[e2e] FAIL:", err);
  process.exit(1);
});

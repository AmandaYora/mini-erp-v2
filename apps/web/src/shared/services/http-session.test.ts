import { AxiosError, type AxiosResponse, type InternalAxiosRequestConfig } from "axios";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import {
  httpClient,
  resetRefreshForTest,
  setAuthExpiredHandler,
  tokenStore,
} from "@/shared/services/http-client";

// Produksi 2026-11-24: refresh ditolak → handler sesi habis memanggil POST
// /auth/logout tanpa token → 401 → interceptor menganggapnya "sesi habis" lagi
// → logout lagi, ribuan kali. Iterasi yang tersisa membawa token dari login
// baru dan mencabutnya, sehingga pengguna "tidak bisa login kembali".

type Handler = (config: InternalAxiosRequestConfig) => Promise<AxiosResponse>;

function unauthorized(config: InternalAxiosRequestConfig): AxiosError {
  const response = {
    status: 401,
    statusText: "Unauthorized",
    headers: {},
    config,
    data: { success: false, message: "Sesi berakhir, silakan login kembali" },
  } as AxiosResponse;
  return new AxiosError("401", AxiosError.ERR_BAD_REQUEST, config, null, response);
}

function ok(config: InternalAxiosRequestConfig, data: unknown = null): AxiosResponse {
  return { status: 200, statusText: "OK", headers: {}, config, data: { success: true, message: "", data } };
}

function bearer(config: InternalAxiosRequestConfig): string {
  return String(config.headers?.Authorization ?? "");
}

describe("interceptor 401 dan sesi", () => {
  const originalAdapter = httpClient.defaults.adapter;
  const expired = vi.fn();
  // Header dicatat saat dikirim: retry memakai ulang objek config yang sama.
  let calls: string[];

  function useAdapter(fn: Handler) {
    httpClient.defaults.adapter = ((config: InternalAxiosRequestConfig) => {
      calls.push(bearer(config));
      return fn(config);
    }) as typeof originalAdapter;
  }

  beforeEach(() => {
    calls = [];
    expired.mockReset();
    setAuthExpiredHandler(expired);
    localStorage.clear();
    resetRefreshForTest();
  });
  afterEach(() => {
    httpClient.defaults.adapter = originalAdapter;
    localStorage.clear();
  });

  it("401 dari /auth/logout tidak memicu sesi-habis (tidak ada loop)", async () => {
    tokenStore.set("A1", "R1");
    useAdapter(async (config) => {
      throw unauthorized(config);
    });
    const err = await httpClient.post("/api/v1/auth/logout").catch((e) => e);
    expect(err.status).toBe(401);
    expect(expired).not.toHaveBeenCalled();
    expect(calls).toHaveLength(1);
  });

  it("401 basi (token sudah diganti login baru) diulang dengan token baru, sesi baru utuh", async () => {
    tokenStore.set("A1", "R1");
    useAdapter(async (config) => {
      if (bearer(config) === "Bearer A1") {
        // Pengguna login ulang selagi request lama berjalan.
        tokenStore.set("A2", "R2");
        throw unauthorized(config);
      }
      return ok(config, { fine: true });
    });
    const res = await httpClient.get("/api/v1/auth/me");
    expect(res.status).toBe(200);
    expect(calls).toEqual(["Bearer A1", "Bearer A2"]);
    expect(expired).not.toHaveBeenCalled();
    expect(tokenStore.access).toBe("A2");
    expect(tokenStore.refresh).toBe("R2");
  });

  it("tanpa token tersimpan: 401 ditolak apa adanya, tanpa sesi-habis", async () => {
    useAdapter(async (config) => {
      throw unauthorized(config);
    });
    const err = await httpClient.get("/api/v1/products").catch((e) => e);
    expect(err.status).toBe(401);
    expect(err.message).toBe("Sesi berakhir, silakan login kembali");
    expect(expired).not.toHaveBeenCalled();
  });
});

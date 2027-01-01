import { AxiosError } from "axios";
import type { InternalAxiosRequestConfig } from "axios";
import { afterEach, describe, expect, it } from "vitest";
import { formatApiError, httpClient } from "@/shared/services/http-client";

describe("galat pada unduhan (responseType blob)", () => {
  const original = httpClient.defaults.adapter;
  afterEach(() => {
    httpClient.defaults.adapter = original;
  });

  function failWith(data: Blob) {
    httpClient.defaults.adapter = ((config: InternalAxiosRequestConfig) =>
      Promise.reject(
        new AxiosError("gagal", "ERR_BAD_REQUEST", config, null, {
          data, status: 409, statusText: "", headers: {}, config,
        }),
      )) as typeof original;
    return httpClient.get("/unduh", { responseType: "blob" }).catch((e: unknown) => formatApiError(e));
  }

  it("meneruskan pesan server yang datang sebagai Blob JSON", async () => {
    const body = JSON.stringify({ success: false, message: "Pilih satu cabang" });
    expect(await failWith(new Blob([body], { type: "application/json" }))).toBe("Pilih satu cabang");
  });

  it("memakai pesan umum bila isinya bukan JSON", async () => {
    expect(await failWith(new Blob(["<html>"], { type: "application/json" }))).toBe("Terjadi kesalahan jaringan");
    expect(await failWith(new Blob(["x"], { type: "text/html" }))).toBe("Terjadi kesalahan jaringan");
  });
});

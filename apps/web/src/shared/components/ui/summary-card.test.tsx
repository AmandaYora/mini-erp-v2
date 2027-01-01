import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";
import { SummaryCard } from "./summary-card";

afterEach(cleanup);

describe("SummaryCard", () => {
  it("nominal tidak pernah dipotong; yang lebih panjang mengecil", () => {
    render(
      <>
        <SummaryCard label="Omzet" value="Rp 888.888.888.888" />
        <SummaryCard label="Aset" value="Rp 1.888.888.888.888.000" />
      </>,
    );
    const size = (text: string) => {
      const el = screen.getByText(text);
      expect(el.className).not.toMatch(/truncate|overflow-hidden/);
      return Number(/([\d.]+)cqi/.exec(el.style.fontSize)?.[1]);
    };
    expect(size("Rp 888.888.888.888")).toBe(10.4);
    expect(size("Rp 1.888.888.888.888.000")).toBeLessThan(10.4);
  });
});

import { beforeEach, describe, expect, it, vi } from "vitest";
import { api, type Hit } from "./api";
import { ensureSearchHit } from "./search-add";

vi.mock("./api", () => ({
  api: { addWatch: vi.fn(), addInstrument: vi.fn() },
}));

const hit = (overrides: Partial<Hit>): Hit => ({
  code: "0P0000XW77.BO",
  name: "Anjali Mutual Fund Direct Growth",
  class: "mutual_fund",
  venue: "Bombay",
  price: null,
  ...overrides,
});

describe("ensureSearchHit", () => {
  beforeEach(() => vi.resetAllMocks());

  it("adds a mutual fund so its page has an instrument row", async () => {
    await ensureSearchHit(hit({}), new Set());
    expect(api.addInstrument).toHaveBeenCalledWith(
      "0P0000XW77.BO",
      "Anjali Mutual Fund Direct Growth",
      "mutual_fund",
    );
    expect(api.addWatch).not.toHaveBeenCalled();
  });

  it("still opens the page for an archived fund", async () => {
    vi.mocked(api.addInstrument).mockRejectedValue(
      new Error("0P0000XW77.BO is archived — restore it from its own page"),
    );
    await expect(ensureSearchHit(hit({}), new Set())).resolves.toBeUndefined();
  });

  it("watches an unwatched stock and skips one already watched", async () => {
    const stock = hit({ code: "INFY.NS", class: "stock", venue: "NSE" });
    await ensureSearchHit(stock, new Set());
    expect(api.addWatch).toHaveBeenCalledWith("INFY.NS", stock.name, "stock");
    vi.clearAllMocks();
    await ensureSearchHit(stock, new Set(["INFY.NS"]));
    expect(api.addWatch).not.toHaveBeenCalled();
  });

  it("tolerates a stock already in the book or already watching", async () => {
    const stock = hit({ code: "INFY.NS", class: "stock", venue: "NSE" });
    for (const message of ["INFY.NS is in the book", "already watching this name"]) {
      vi.mocked(api.addWatch).mockRejectedValue(new Error(message));
      await expect(ensureSearchHit(stock, new Set())).resolves.toBeUndefined();
    }
  });
});

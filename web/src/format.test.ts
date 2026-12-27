import { describe, expect, it } from "vitest";
import { fieldNum, prettyName, round3 } from "./format";

describe("round3", () => {
  it("caps a long float at three decimals", () => {
    expect(round3(45.1234567)).toBe(45.123);
    expect(round3(2425.742)).toBe(2425.742);
    expect(round3(10.000000000002)).toBe(10);
  });

  it("prefills an input without a long tail", () => {
    expect(fieldNum(2425.7420000000004)).toBe("2425.742");
    expect(fieldNum(10000.000000000002)).toBe("10000");
    expect(fieldNum(null)).toBe("");
    expect(fieldNum(undefined)).toBe("");
  });
});

describe("prettyName", () => {
  it("title-cases an all-caps company name and keeps its acronyms", () => {
    expect(prettyName("INFOSYS LIMITED")).toBe("Infosys Limited");
    expect(prettyName("HDFC BANK LIMITED")).toBe("HDFC Bank Limited");
    expect(prettyName("BANK OF BARODA")).toBe("Bank of Baroda");
    expect(prettyName("M&M FINANCIAL SERVICES")).toBe("M&M Financial Services");
    expect(prettyName("HDFC FLEXI CAP FUND - DIRECT PLAN - GROWTH")).toBe(
      "HDFC Flexi Cap Fund - Direct Plan - Growth",
    );
  });

  it("leaves a name that is already mixed case alone", () => {
    expect(prettyName("Infosys Limited")).toBe("Infosys Limited");
    expect(prettyName("HDFC Bank Limited")).toBe("HDFC Bank Limited");
    expect(prettyName("")).toBe("");
  });
});

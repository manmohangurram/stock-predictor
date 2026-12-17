/**
 * What a tab sends. Pure, so the shape can be read without a browser: numbers are parsed, the
 * turnover floor is converted from crore, and a secret is only included when one was typed — an
 * empty box means "keep the stored key", never "clear it".
 */
import type { Settings } from "./api";

export type Tab = "money" | "risk" | "model" | "notifications" | "cadence" | "network";

const LAKH = 100_000;

const num = (v: string | undefined): number => Number(v ?? 0);
const text = (v: string | undefined): string => String(v ?? "").trim();

function limits(values: Record<string, string>, mode: "long" | "trade") {
  return {
    min_profit_pct: num(values[`${mode}_min_profit_pct`]),
    max_profit_pct: num(values[`${mode}_max_profit_pct`]),
    min_trade_amount: num(values[`${mode}_min_trade_amount`]),
    max_trade_amount: num(values[`${mode}_max_trade_amount`]),
    max_instrument_pct: num(values[`${mode}_max_instrument_pct`]),
  };
}

export type PatchResult =
  { patch: Parameters<typeof import("./api").api.putSettings>[0] } | { error: string };

export function patchFor(tab: Tab, values: Record<string, string>): PatchResult {
  switch (tab) {
    case "money":
      return {
        patch: {
          budget: num(values.budget),
          trading_budget: num(values.trading_budget),
          mf_budget: num(values.mf_budget),
          currency: text(values.currency),
          pause: {
            reason: text(values.pause_reason),
            purses: {
              stock: {
                from: text(values.pause_stock_from),
                to: text(values.pause_stock_to),
              },
              mf: { from: text(values.pause_mf_from), to: text(values.pause_mf_to) },
              trade: {
                from: text(values.pause_trade_from),
                to: text(values.pause_trade_to),
              },
            },
          },
        },
      };
    case "risk":
      return {
        patch: {
          limits_long: limits(values, "long"),
          limits_trade: limits(values, "trade"),
          entry_slippage_pct: num(values.entry_slippage_pct),
          limit_band_atr: num(values.limit_band_atr),
          stcg_tax_pct: num(values.stcg_tax_pct),
          ltcg_tax_pct: num(values.ltcg_tax_pct),
          ltcg_exempt: num(values.ltcg_exempt),
          ltcg_after_months: num(values.ltcg_after_months),
        },
      };
    case "model": {
      const key = text(values.llm_key);
      return {
        patch: {
          llm_provider: text(values.llm_provider),
          llm_model: text(values.llm_model),
          llm_base_url: text(values.llm_base_url),
          ...(key ? { llm_key: key } : {}),
        },
      };
    }
    case "notifications": {
      const token = text(values.ntfy_token);
      const pass = text(values.pushgo_password);
      const gatewayToken = text(values.pushgo_token);
      return {
        patch: {
          ntfy_enabled: values.ntfy_enabled === "1",
          ntfy_topic: text(values.ntfy_topic),
          ntfy_url: text(values.ntfy_url),
          ...(token ? { ntfy_token: token } : {}),
          pushgo_enabled: values.pushgo_enabled === "1",
          pushgo_url: text(values.pushgo_url),
          pushgo_channel: text(values.pushgo_channel),
          ...(pass ? { pushgo_password: pass } : {}),
          ...(gatewayToken ? { pushgo_token: gatewayToken } : {}),
        },
      };
    }
    case "cadence": {
      const lakh = num(values.scan_min_turnover);
      if (!Number.isInteger(lakh)) {
        return {
          error:
            "Turnover floor: enter a whole number of lakh (1 lakh is 1,00,000; 100 lakh is 1 crore).",
        };
      }
      let planTimes: unknown;
      try {
        planTimes = JSON.parse(values.plan_times ?? "");
      } catch {
        return { error: "Plan run times: the times could not be read." };
      }
      return {
        patch: {
          poll_secs: num(values.poll_secs),
          off_hours_secs: num(values.off_hours_secs),
          news_poll_mins: num(values.news_poll_mins),
          prompt_window_hours: num(values.prompt_window_hours),
          daily_cap: num(values.daily_cap),
          min_price_move: num(values.min_price_move),
          scan_min_price: num(values.scan_min_price),
          scan_min_turnover: Math.round(lakh * LAKH),
          scan_locked_pct: num(values.scan_locked_pct),
          scan_max_offers: num(values.scan_max_offers),
          plan_times: planTimes as never,
        },
      };
    }
    case "network": {
      const proxy = text(values.proxy);
      return {
        patch: {
          proxy_bypass: text(values.proxy_bypass),
          ...(proxy ? { proxy } : {}),
        },
      };
    }
  }
}

/** The values a tab starts from, so a discard is a re-seed rather than a reload. */
export function seed(tab: Tab, s: Settings): Record<string, string> {
  const v: Record<string, string> = {};
  switch (tab) {
    case "money":
      return {
        budget: String(Math.round(s.budget)),
        mf_budget: String(Math.round(s.mf_budget)),
        trading_budget: String(Math.round(s.trading_budget)),
        currency: s.currency,
        pause_reason: s.pause.reason,
        pause_stock_from: s.pause.purses.stock.from,
        pause_stock_to: s.pause.purses.stock.to,
        pause_mf_from: s.pause.purses.mf.from,
        pause_mf_to: s.pause.purses.mf.to,
        pause_trade_from: s.pause.purses.trade.from,
        pause_trade_to: s.pause.purses.trade.to,
      };
    case "risk":
      for (const mode of ["long", "trade"] as const) {
        for (const [k, val] of Object.entries(s[`limits_${mode}`])) v[`${mode}_${k}`] = String(val);
      }
      v.entry_slippage_pct = String(s.runtime.entry_slippage_pct);
      v.limit_band_atr = String(s.runtime.limit_band_atr);
      v.stcg_tax_pct = String(s.runtime.stcg_tax_pct);
      v.ltcg_tax_pct = String(s.runtime.ltcg_tax_pct);
      v.ltcg_exempt = String(s.runtime.ltcg_exempt);
      v.ltcg_after_months = String(s.runtime.ltcg_after_months);
      return v;
    case "model":
      return {
        llm_provider: s.llm_provider,
        llm_model: s.llm_model,
        llm_base_url: s.llm_base_url,
        llm_key: "",
      };
    case "notifications":
      return {
        ntfy_enabled: s.ntfy_enabled ? "1" : "0",
        ntfy_topic: s.ntfy_topic,
        ntfy_url: s.ntfy_url,
        ntfy_token: "",
        pushgo_enabled: s.pushgo_enabled ? "1" : "0",
        pushgo_url: s.pushgo_url,
        pushgo_channel: s.pushgo_channel,
        pushgo_password: "",
        pushgo_token: "",
      };
    case "cadence":
      return {
        poll_secs: String(s.runtime.poll_secs),
        off_hours_secs: String(s.runtime.off_hours_secs),
        news_poll_mins: String(s.runtime.news_poll_mins),
        prompt_window_hours: String(s.runtime.prompt_window_hours),
        daily_cap: String(s.runtime.daily_cap),
        min_price_move: String(s.runtime.min_price_move),
        scan_min_price: String(s.runtime.scan_min_price),
        scan_min_turnover: String(s.runtime.scan_min_turnover / LAKH),
        scan_locked_pct: String(s.runtime.scan_locked_pct),
        scan_max_offers: String(s.runtime.scan_max_offers),
        plan_times: JSON.stringify(s.plan_times),
      };
    case "network":
      return {
        proxy: "",
        proxy_bypass: s.runtime.proxy_bypass ?? "",
      };
  }
}

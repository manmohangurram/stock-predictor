# How it decides

The pipeline, the three purses, and why the stock and short-term books are separate even for the
same symbol.

- **Tracks a real portfolio** across stocks, mutual funds and IPO applications, with three
  independent purses — long-term stocks, mutual funds and the short-term book — that never draw on
  each other.
- **Keeps a permanent record**: every buy and sell is a row in `trades`, with the market close on
  the day of the fill, and realised profit/loss computed at sale time. Older fills can be
  backdated.
- **Suggests decisions with an exit plan.** A stock buy must carry both a stop and a take-profit, or
  it is discarded. Every decision shows money at risk, risk per unit and reward:risk, computed from
  the validated levels rather than reported by the model.
- **Respects your budget.** Spend is capped by the ledger; a signal that would overspend is
  recorded as `BLOCKED` with the shortfall and never pushes a notification.
- **Knows its own limits.** Each stock/trade limit set has five numbers — minimum and maximum profit,
  minimum and maximum per trade, and a cap on exposure to any single instrument. They are passed into
  the prompt and enforced in the validator, so neither the rules nor the model can exceed them.
- **Explains silence.** Each instrument page shows which rule blocked a trade and with what
  numbers, so an empty ledger is never a mystery.
- **Pushes to your phone** through ntfy, PushGo, or both — configured in Settings, testable from the
  same page, one notification per actionable change or plan and nothing else.
- **Costs little.** A per-stock model call needs a price move or a new headline, and the daily and
  scheduled book plans (`plan_stock_v1`, `plan_mf_v1`, `plan_trade_v1`) are asked once per slot; the
  static prompt block is a cacheable prefix.

Three purses, one process. The difference is _capital and rules_, not a different engine.

|              | Long-term stocks                                                      | Mutual funds                                           | Short-term                                                         |
| ------------ | --------------------------------------------------------------------- | ------------------------------------------------------ | ------------------------------------------------------------------ |
| Purse        | Long-term stock pot                                                   | Fund pot                                               | Trade pot                                                          |
| Limits       | Its own five numbers                                                  | No stop/target; no per-trade ceiling (sized in rupees) | Its own five numbers, usually tighter                              |
| Holdings     | Separate positions, even in the same symbol                           | Separate fund positions                                | Separate positions, even in the same symbol                        |
| Mutual funds | No                                                                    | Yes — bought at NAV and held                           | **No**: no intraday exit exists, so the API and the page refuse it |
| History      | Own fills and realised P&L                                            | Own fills and NAV history                              | Own fills and realised P&L                                         |
| Decision     | Daily `plan_stock_v1` book plan plus per-stock calls on the poll tick | Daily `plan_mf_v1` book plan                           | Scheduled `plan_trade_v1` book plan every 2 hours in session       |

**How the server behaves differently for them:** the poll tick gathers the active instruments for the
long-term book using its limits, while the fund and trade books are decided by their own book plans
from their own purse, candidates and limits. Cash, exposure and the per-trade caps are computed per
purse, which is why a swing trade cannot block a long-term buy. One instrument can appear in both
books with two independent positions (for example, a stock held long-term while the trade book holds
it separately).

The short-term plan reads the day's NSE movers and freshly listed IPOs, may propose 0–2 moves as one
group, gives every buy a stop, target and expiry of at most three sessions, and its stop, target and
expiry exits are recorded as pending SELL decisions on the poll tick. The long-term and fund plans
are asked once per partition day and may propose moves across the whole book.

---

Back to the [README](../README.md) · configuration in [configuration.md](configuration.md)

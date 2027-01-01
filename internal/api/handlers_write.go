package api

import (
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"stock-predictor/internal/db/repo"
	"stock-predictor/internal/httpx"
	"stock-predictor/internal/ledger"
	"stock-predictor/internal/models"
	"stock-predictor/internal/notify"
	"stock-predictor/internal/rules"
	"stock-predictor/internal/runs"
	"stock-predictor/internal/trades"
	"stock-predictor/internal/tstamp"
)

func httpxClientFor(rt *rules.Runtime) (*http.Client, error) {
	return httpx.Client(rt, 20)
}

func archiveInstrument(c *gin.Context, st *AppState) {
	symbol := c.Param("symbol")
	if resolved, err := st.Repo.Instruments.Symbol(symbol); err == nil {
		symbol = resolved
	}
	instruments := st.Repo.Instruments
	state, err := instruments.StateBySymbol(symbol)
	if err == sql.ErrNoRows {
		respondErr(c, notFound("no instrument "+symbol))
		return
	}
	if err != nil {
		respondErr(c, internalErr(err))
		return
	}
	if state.Archived.Valid {
		respondErr(c, badRequest(symbol+" is already archived"))
		return
	}
	held, err := instruments.HeldQty(state.ID)
	if err != nil {
		respondErr(c, internalErr(err))
		return
	}
	if held > 0 {
		respondErr(c, badRequest(fmt.Sprintf(
			"cannot archive %s while %v units are held — sell it first", symbol, held)))
		return
	}
	if err := instruments.Archive(state.ID, time.Now()); err != nil {
		respondErr(c, internalErr(err))
		return
	}
	slog.Info("instrument archived", "symbol", symbol, "id", state.ID)
	c.JSON(http.StatusOK, gin.H{"symbol": symbol, "archived": true, "deleted": false})
}

// deleteInstrument erases one instrument and everything recorded against it, and returns its cash to the pot.
func deleteInstrument(c *gin.Context, st *AppState) {
	symbol := c.Param("symbol")
	if resolved, err := st.Repo.Instruments.Symbol(symbol); err == nil {
		symbol = resolved
	}
	instruments := st.Repo.Instruments
	id, classRaw, err := instruments.IDAndClassBySymbol(symbol)
	if err == sql.ErrNoRows {
		respondErr(c, notFound("no instrument "+symbol))
		return
	}
	if err != nil {
		respondErr(c, internalErr(err))
		return
	}
	held, err := instruments.HeldQty(id)
	if err != nil {
		respondErr(c, internalErr(err))
		return
	}
	if held > 0 {
		respondErr(c, badRequest(fmt.Sprintf(
			"cannot delete %s while %v units are held — sell it first", symbol, held)))
		return
	}
	class, err := models.ParseAssetClass(classRaw)
	if err != nil {
		respondErr(c, internalErr(err))
		return
	}
	bucket := rules.BucketFor(class)

	type refund struct {
		mode   models.Mode
		amount float64
	}
	var cashChange float64
	// Cash rows carry no instrument id, so the fills say how much of the pot this symbol moved.
	if err := instruments.DeleteRecords(id, symbol, func(tx *sql.Tx, rows []repo.RefundRow) error {
		var refunds []refund
		for _, row := range rows {
			mode, err := models.ParseMode(row.Mode)
			if err != nil {
				return err
			}
			if amount := row.Spent - row.Got; math.Abs(amount) > 1e-9 {
				refunds = append(refunds, refund{mode: mode, amount: amount})
				cashChange += amount
			}
		}
		for _, r := range refunds {
			if err := rules.RecordOn(tx, rules.NewCashEntry{
				Kind: rules.CashAdjust, Amount: r.amount,
				Reference: "delete " + symbol, Bucket: bucket,
			}, tstampNow(), r.mode); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		respondErr(c, internalErr(err))
		return
	}
	slog.Info("instrument deleted", "symbol", symbol, "id", id, "cash", cashChange)
	c.JSON(http.StatusOK, gin.H{
		"symbol": symbol, "deleted": true, "cash": math.Round(cashChange*100) / 100,
	})
}

func restoreInstrument(c *gin.Context, st *AppState) {
	symbol := c.Param("symbol")
	id, err := instrumentIDBySymbol(st, symbol)
	if err != nil {
		respondErr(c, err)
		return
	}
	res, err := st.Repo.Instruments.RestoreArchived(id)
	if err != nil {
		respondErr(c, internalErr(err))
		return
	}
	if res == 0 {
		respondErr(c, badRequest(symbol+" is not archived — there is nothing to restore"))
		return
	}
	slog.Info("instrument restored", "symbol", symbol, "id", id)
	c.JSON(http.StatusOK, gin.H{"symbol": symbol, "restored": true})
}

func setTargetProfit(c *gin.Context, st *AppState) {
	var body struct {
		TargetProfitPct *float64 `json:"target_profit_pct"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		respondErr(c, badRequest("invalid body"))
		return
	}
	id, err := instrumentIDBySymbol(st, c.Param("symbol"))
	if err != nil {
		respondErr(c, err)
		return
	}
	if body.TargetProfitPct != nil {
		p := *body.TargetProfitPct
		if !(p > 0) || p > 1000 {
			respondErr(c, badRequest("target_profit_pct must be between 0 and 1000"))
			return
		}
		limits, err := rules.LimitsFor(st.Pool, models.ModeLong)
		if err != nil {
			respondErr(c, internalErr(err))
			return
		}
		if !limits.AllowsTarget(p) {
			respondErr(c, badRequest(fmt.Sprintf(
				"target_profit_pct must sit inside the pot's band %.1f%%–%.1f%%",
				limits.MinProfitPct, limits.MaxProfitPct)))
			return
		}
	}
	if err := st.Repo.Instruments.SetTargetProfit(id, body.TargetProfitPct); err != nil {
		respondErr(c, internalErr(err))
		return
	}
	c.JSON(http.StatusOK, gin.H{"symbol": c.Param("symbol"), "target_profit_pct": body.TargetProfitPct})
}

type tradeBody struct {
	Side  string  `json:"side"`
	Qty   float64 `json:"qty"`
	Price float64 `json:"price"`
	Note  *string `json:"note"`
	At    *string `json:"at"`
	Mode  *string `json:"mode"`
}

func recordTrade(c *gin.Context, st *AppState) {
	var body tradeBody
	if err := c.ShouldBindJSON(&body); err != nil {
		respondErr(c, badRequest("invalid body"))
		return
	}
	side, err := trades.ParseSide(body.Side)
	if err != nil {
		respondErr(c, badRequest(err.Error()))
		return
	}
	mode := models.ModeLong
	if body.Mode != nil {
		m, perr := models.ParseMode(*body.Mode)
		if perr != nil {
			respondErr(c, badRequest(perr.Error()))
			return
		}
		mode = m
	}
	id, err := instrumentIDBySymbol(st, c.Param("symbol"))
	if err != nil {
		respondErr(c, err)
		return
	}
	var at *time.Time
	if body.At != nil {
		when, perr := trades.ParseWhen(*body.At, time.Now().UTC())
		if perr != nil {
			respondErr(c, badRequest(perr.Error()))
			return
		}
		at = &when
	}
	if rerr := trades.Record(st.Pool, id, side, body.Qty, body.Price, body.Note, at, mode); rerr != nil {
		respondErr(c, badRequest(rerr.Error()))
		return
	}
	c.JSON(http.StatusOK, gin.H{"recorded": true, "symbol": c.Param("symbol")})
}

func editTrade(c *gin.Context, st *AppState) {
	id := c.Param("id")
	var body struct {
		Qty   *float64 `json:"qty"`
		Price *float64 `json:"price"`
		At    *string  `json:"at"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		respondErr(c, badRequest("invalid body"))
		return
	}
	var at *time.Time
	if body.At != nil {
		when, perr := trades.ParseWhen(*body.At, time.Now().UTC())
		if perr != nil {
			respondErr(c, badRequest(perr.Error()))
			return
		}
		at = &when
	}
	if err := trades.Edit(st.Pool, id, body.Qty, body.Price, at); err != nil {
		respondErr(c, badRequest(err.Error()))
		return
	}
	c.JSON(http.StatusOK, gin.H{"id": c.Param("id"), "edited": true})
}

func deleteTrade(c *gin.Context, st *AppState) {
	id := c.Param("id")
	if derr := trades.Delete(st.Pool, id); derr != nil {
		respondErr(c, badRequest(derr.Error()))
		return
	}
	c.JSON(http.StatusOK, gin.H{"id": c.Param("id"), "deleted": true})
}

func postPosition(c *gin.Context, st *AppState) {
	var body struct {
		Symbol  string   `json:"symbol"`
		Qty     float64  `json:"qty"`
		AvgCost float64  `json:"avg_cost"`
		Stop    *float64 `json:"stop"`
		Target  *float64 `json:"target"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		respondErr(c, badRequest("invalid body"))
		return
	}
	if !(body.Qty > 0) || !(body.AvgCost > 0) {
		respondErr(c, badRequest("qty and avg_cost must be positive"))
		return
	}
	id, err := instrumentIDBySymbol(st, body.Symbol)
	if err != nil {
		respondErr(c, err)
		return
	}
	cost := rules.Cost(body.Qty, body.AvgCost, models.ClassStock)
	fits, ferr := rules.Fits(st.Pool, cost)
	if ferr != nil {
		respondErr(c, internalErr(ferr))
		return
	}
	if !fits {
		respondErr(c, badRequest("does not fit the budget"))
		return
	}
	now := time.Now()
	if err := st.Repo.Positions.Add(repo.PositionInsert{
		InstrumentID: id, Qty: body.Qty, AvgCost: body.AvgCost, Stop: body.Stop,
		Target: body.Target, Now: now,
	}, func(tx *sql.Tx) error {
		return rules.RecordOn(tx, rules.NewCashEntry{
			Kind: rules.CashBuy, Amount: -cost,
			Reference: fmt.Sprintf("buy %s @ %v", body.Symbol, body.AvgCost),
		}, tstamp.From(now), models.ModeLong)
	}); err != nil {
		respondErr(c, internalErr(err))
		return
	}
	row, err := ledgerPosition(st.Pool, body.Symbol)
	if err != nil {
		respondErr(c, internalErr(err))
		return
	}
	if row == nil {
		respondErr(c, internalErr(fmt.Errorf("position for %s vanished after add", body.Symbol)))
		return
	}
	c.JSON(http.StatusOK, row)
}

func ledgerPosition(pool *sql.DB, symbol string) (*ledger.PositionRow, error) {
	rows, err := ledger.Positions(pool, models.ModeLong)
	if err != nil {
		return nil, err
	}
	for i := range rows {
		if rows[i].Symbol == symbol && rows[i].State == "open" {
			return &rows[i], nil
		}
	}
	return nil, nil
}

func patchPosition(c *gin.Context, st *AppState) {
	id := c.Param("id")
	var body struct {
		Qty    *float64 `json:"qty"`
		Stop   *float64 `json:"stop"`
		Target *float64 `json:"target"`
		State  *string  `json:"state"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		respondErr(c, badRequest("invalid body"))
		return
	}
	if body.Qty != nil && !(*body.Qty > 0) {
		respondErr(c, badRequest("qty must be positive"))
		return
	}
	if body.State != nil && *body.State != "open" && *body.State != "closed" {
		respondErr(c, badRequest("state must be open or closed"))
		return
	}
	oldQty, avgCost, err := st.Repo.Positions.QtyAndCost(id)
	if err == sql.ErrNoRows {
		respondErr(c, notFound("no position"))
		return
	} else if err != nil {
		respondErr(c, internalErr(err))
		return
	}
	if err := st.Repo.Positions.Patch(id, oldQty,
		repo.PositionPatch{Qty: body.Qty, Stop: body.Stop, Target: body.Target, State: body.State},
		func(tx *sql.Tx, sold float64, classRaw string, hasClass bool) error {
			bucket := ""
			if hasClass {
				class, _ := models.ParseAssetClass(classRaw)
				bucket = rules.BucketFor(class)
			}
			if math.Abs(sold) <= 1e-9 {
				return nil
			}
			kind, ref := rules.CashSell, fmt.Sprintf("sell position %s", id)
			if sold < 0 {
				kind, ref = rules.CashBuy, fmt.Sprintf("buy position %s", id)
			}
			return rules.RecordOn(tx, rules.NewCashEntry{
				Kind: kind, Amount: sold * avgCost, Reference: ref, Bucket: bucket,
			}, tstampNow(), models.ModeLong)
		}); err != nil {
		respondErr(c, internalErr(err))
		return
	}
	c.JSON(http.StatusOK, gin.H{"id": c.Param("id"), "updated": true})
}

func deletePosition(c *gin.Context, st *AppState) {
	id := c.Param("id")
	qty, state, err := st.Repo.Positions.PositionState(id)
	if err == sql.ErrNoRows {
		respondErr(c, notFound("no position"))
		return
	}
	if err != nil {
		respondErr(c, internalErr(err))
		return
	}
	if state != "closed" || qty > 1e-9 {
		respondErr(c, badRequest(fmt.Sprintf(
			"cannot delete position %s while it is %s with %v units — sell or correct its fills first",
			id, state, qty)))
		return
	}
	n, err := st.Repo.Positions.DeleteClosed(id)
	if err != nil {
		respondErr(c, internalErr(err))
		return
	}
	if n == 0 {
		respondErr(c, notFound("no position"))
		return
	}
	slog.Info("closed position deleted", "id", id)
	c.JSON(http.StatusOK, gin.H{"id": id, "deleted": true})
}

func postIPO(c *gin.Context, st *AppState) {
	var body struct {
		Symbol string  `json:"symbol"`
		Qty    float64 `json:"qty"`
		Price  float64 `json:"price"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		respondErr(c, badRequest("invalid body"))
		return
	}
	id, err := instrumentIDBySymbol(st, body.Symbol)
	if err != nil {
		respondErr(c, err)
		return
	}
	if err := rules.ReserveIPO(st.Pool, id, body.Qty, body.Price); err != nil {
		respondErr(c, badRequest(err.Error()))
		return
	}
	c.JSON(http.StatusOK, gin.H{"reserved": true})
}

type approveBody struct {
	Qty   *float64 `json:"qty"`
	Price *float64 `json:"price"`
	At    *string  `json:"at"`
	Fills []struct {
		ID    string   `json:"id"`
		Qty   *float64 `json:"qty"`
		Price *float64 `json:"price"`
	} `json:"fills"`
}

func approveSignal(c *gin.Context, st *AppState) {
	id := c.Param("id")
	var body approveBody
	if err := c.ShouldBindJSON(&body); err != nil {
		respondErr(c, badRequest("invalid body"))
		return
	}
	planID, err := st.Repo.Signals.PlanID(id)
	if err != nil && err != sql.ErrNoRows {
		respondErr(c, internalErr(err))
		return
	}
	if planID.Valid && planID.String != "" {
		approvePlan(c, st, id, planID.String, body)
		return
	}

	sig, err := st.Repo.Signals.ApprovalInput(id)
	if err == sql.ErrNoRows {
		respondErr(c, notFound("no decision "+id))
		return
	}
	if err != nil {
		respondErr(c, internalErr(err))
		return
	}
	if sig.Status != "pending" {
		respondErr(c, badRequest("decision "+id+" is already "+sig.Status))
		return
	}
	var side trades.Side
	switch sig.Action {
	case "BUY":
		side = trades.SideBuy
	case "SELL":
		side = trades.SideSell
	default:
		respondErr(c, badRequest("a "+sig.Action+" decision has nothing to record"))
		return
	}
	fillQty := 0.0
	hasQty := false
	if body.Qty != nil && *body.Qty > 0 {
		fillQty, hasQty = *body.Qty, true
	} else if sig.Qty.Valid && sig.Qty.Float64 > 0 {
		fillQty, hasQty = sig.Qty.Float64, true
	}
	if !hasQty {
		respondErr(c, badRequest("quantity is required — the decision did not propose one"))
		return
	}
	fillPrice := 0.0
	hasPrice := false
	if body.Price != nil && *body.Price > 0 {
		fillPrice, hasPrice = *body.Price, true
	} else if sig.Entry.Valid && sig.Entry.Float64 > 0 {
		fillPrice, hasPrice = sig.Entry.Float64, true
	}
	if !hasPrice {
		respondErr(c, badRequest("price is required"))
		return
	}
	mode, perr := models.ParseMode(sig.Mode)
	if perr != nil {
		respondErr(c, badRequest(perr.Error()))
		return
	}
	whenRaw := ""
	if body.At != nil {
		whenRaw = *body.At
	}
	when, terr := trades.ParseWhen(whenRaw, time.Now().UTC())
	if terr != nil {
		respondErr(c, badRequest(terr.Error()))
		return
	}
	note := fmt.Sprintf("decision %s", id)
	recorded := false
	var recordErr error
	err = st.Repo.Fills.Record(func(tx *sql.Tx) error {
		n, err := st.Repo.Signals.ApproveTx(tx, id, fillQty, fillPrice, time.Now())
		if err != nil {
			return err
		}
		if n == 0 {
			return badRequest("decision " + id + " is already decided")
		}
		if _, found, err := repo.NewFillTx(tx).TradedNote(note, sig.InstrumentID); err != nil {
			return err
		} else if found {
			return nil
		}
		if rerr := trades.RecordOn(tx, sig.InstrumentID, side, fillQty, fillPrice, &note, &when, mode); rerr != nil {
			recordErr = rerr
			return rerr
		}
		if aerr := st.Repo.Positions.ApplyExitTx(tx, sig.InstrumentID, string(mode),
			nullFloat(sig.Stop), nullFloat(sig.Target)); aerr != nil {
			return aerr
		}
		recorded = true
		return nil
	})
	if err != nil {
		if apiErr, ok := err.(*ApiError); ok {
			respondErr(c, apiErr)
		} else if recordErr != nil {
			respondErr(c, badRequest(recordErr.Error()))
		} else {
			respondErr(c, internalErr(err))
		}
		return
	}
	slog.Info("decision approved", "id", id, "side", side, "qty", fillQty, "price", fillPrice,
		"recorded", recorded)
	c.JSON(http.StatusOK, gin.H{
		"id": c.Param("id"), "status": "approved", "filled_qty": fillQty,
		"filled_price": fillPrice, "recorded": recorded,
	})
}

type planLeg struct {
	ID           string
	InstrumentID string
	Action       string
	Qty          *float64
	Entry        *float64
	Stop         *float64
	Target       *float64
	Mode         string
}

func approvePlan(c *gin.Context, st *AppState, id, plan string, body approveBody) {
	stored, err := st.Repo.Signals.PendingLegs(plan)
	if err != nil {
		respondErr(c, internalErr(err))
		return
	}
	legs := []planLeg{}
	for _, leg := range stored {
		row := planLeg{ID: leg.ID, InstrumentID: leg.InstrumentID, Action: leg.Action, Mode: leg.Mode}
		if leg.Qty.Valid {
			row.Qty = &leg.Qty.Float64
		}
		if leg.Entry.Valid {
			row.Entry = &leg.Entry.Float64
		}
		if leg.Stop.Valid {
			row.Stop = &leg.Stop.Float64
		}
		if leg.Target.Valid {
			row.Target = &leg.Target.Float64
		}
		legs = append(legs, row)
	}
	if len(legs) == 0 {
		respondErr(c, badRequest(fmt.Sprintf("plan %s has no pending moves left", plan)))
		return
	}
	mode, perr := models.ParseMode(legs[0].Mode)
	if perr != nil {
		respondErr(c, badRequest(perr.Error()))
		return
	}
	type planned struct {
		leg   planLeg
		qty   float64
		price float64
	}
	plan2 := []planned{}
	for _, leg := range legs {
		var q, p *float64
		for _, f := range body.Fills {
			if f.ID == leg.ID {
				q, p = f.Qty, f.Price
				break
			}
		}
		qtyValue := 0.0
		if q != nil && *q > 0 {
			qtyValue = *q
		} else if leg.Qty != nil && *leg.Qty > 0 {
			qtyValue = *leg.Qty
		}
		if qtyValue <= 0 {
			respondErr(c, badRequest(fmt.Sprintf("move %s has no quantity", leg.ID)))
			return
		}
		priceValue := 0.0
		if p != nil && *p > 0 {
			priceValue = *p
		} else if leg.Entry != nil && *leg.Entry > 0 {
			priceValue = *leg.Entry
		}
		if priceValue <= 0 {
			respondErr(c, badRequest(fmt.Sprintf("move %s has no price", leg.ID)))
			return
		}
		plan2 = append(plan2, planned{leg: leg, qty: qtyValue, price: priceValue})
	}
	proceeds, cost := 0.0, 0.0
	for _, p := range plan2 {
		if p.leg.Action == "SELL" {
			proceeds += p.qty * p.price
		} else {
			cost += p.qty * p.price
		}
	}
	bucket := ""
	if classRaw, cerr := st.Repo.Instruments.ClassByID(legs[0].InstrumentID); cerr == nil {
		class, _ := models.ParseAssetClass(classRaw)
		bucket = rules.BucketFor(class)
	}
	var cash float64
	if bucket != "" {
		cash, err = rules.CashInBucket(st.Pool, mode, bucket)
	} else {
		cash, err = rules.AvailableIn(st.Pool, mode)
	}
	if err != nil {
		respondErr(c, internalErr(err))
		return
	}
	if cost > proceeds+cash+1e-9 {
		respondErr(c, badRequest(fmt.Sprintf(
			"the plan does not balance: buys cost %.2f, its sells free %.2f, cash is %.2f",
			cost, proceeds, cash)))
		return
	}
	whenRaw := ""
	if body.At != nil {
		whenRaw = *body.At
	}
	when, terr := trades.ParseWhen(whenRaw, time.Now().UTC())
	if terr != nil {
		respondErr(c, badRequest(terr.Error()))
		return
	}

	legsToPost := []repo.PlanLegPost{}
	for _, p := range plan2 {
		side := trades.SideBuy
		if p.leg.Action == "SELL" {
			side = trades.SideSell
		} else if p.leg.Action != "BUY" {
			respondErr(c, badRequest(fmt.Sprintf("a %s move has nothing to record", p.leg.Action)))
			return
		}
		legsToPost = append(legsToPost, repo.PlanLegPost{
			ID: p.leg.ID, InstrumentID: p.leg.InstrumentID, Side: string(side),
			Note: fmt.Sprintf("decision %s", p.leg.ID), Mode: string(mode),
			Qty: p.qty, Price: p.price, Stop: p.leg.Stop, Target: p.leg.Target,
		})
	}

	// One transaction for the whole plan: a leg that cannot post undoes the legs before it.
	posted, err := st.Repo.Signals.PostPlan(legsToPost, when, time.Now(), string(mode),
		func(tx *sql.Tx, leg repo.PlanLegPost) error {
			return trades.RecordOn(tx, leg.InstrumentID, trades.Side(leg.Side), leg.Qty, leg.Price,
				&leg.Note, &when, mode)
		})
	if err != nil {
		var internal *repo.InternalError
		if errors.As(err, &internal) {
			respondErr(c, internalErr(err))
		} else {
			respondErr(c, badRequest(err.Error()))
		}
		return
	}
	slog.Info("plan approved", "id", id, "plan", plan, "legs", len(posted))
	c.JSON(http.StatusOK, gin.H{"id": c.Param("id"), "plan": plan, "status": "approved", "legs": posted})
}

func rejectSignal(c *gin.Context, st *AppState) {
	id := c.Param("id")
	var body struct {
		Reason *string `json:"reason"`
	}
	_ = c.ShouldBindJSON(&body)
	planID, err := st.Repo.Signals.PlanID(id)
	if err != nil && err != sql.ErrNoRows {
		respondErr(c, internalErr(err))
		return
	}
	var reason *string
	if body.Reason != nil {
		trimmed := strings.TrimSpace(*body.Reason)
		if trimmed != "" {
			reason = &trimmed
		}
	}
	// Rejecting one leg of a plan rejects the plan: half its moves gone is not a plan.
	var n int64
	if planID.Valid && planID.String != "" {
		n, err = st.Repo.Signals.RejectWithPlan(id, planID.String, reason, time.Now())
	} else {
		n, err = st.Repo.Signals.RejectOne(id, reason, time.Now())
	}
	if err != nil {
		respondErr(c, internalErr(err))
		return
	}
	if n == 0 {
		respondErr(c, notFound("no pending decision "+id))
		return
	}
	reasonText := ""
	if reason != nil {
		reasonText = *reason
	}
	slog.Info("decision rejected", "id", id, "reason", reasonText)
	c.JSON(http.StatusOK, gin.H{"id": c.Param("id"), "status": "rejected"})
}

func startRun(c *gin.Context, st *AppState) {
	var body struct {
		Prompt string  `json:"prompt"`
		Symbol *string `json:"symbol"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		respondErr(c, badRequest("invalid body"))
		return
	}
	var prompt runs.Prompt
	var manualKind runs.ManualKind
	switch body.Prompt {
	case "poll":
		prompt, manualKind = runs.Poll, runs.ManualPoll
	case "plan_stock":
		prompt, manualKind = runs.PlanStock, runs.ManualPlanStock
	case "plan_fund":
		prompt, manualKind = runs.PlanFund, runs.ManualPlanFund
	case "plan_trade":
		prompt, manualKind = runs.PlanTrade, runs.ManualPlanTrade
	case "decide":
		prompt, manualKind = runs.Decide, runs.ManualDecide
	case "wire":
		prompt, manualKind = runs.Wire, runs.ManualWire
	case "ipo":
		prompt, manualKind = runs.IPO, runs.ManualIPO
	default:
		respondErr(c, badRequest(fmt.Sprintf("%q is not something that can be run", body.Prompt)))
		return
	}
	var symbol *string
	if body.Symbol != nil {
		trimmed := strings.TrimSpace(*body.Symbol)
		if trimmed != "" {
			symbol = &trimmed
		}
	}
	if prompt == runs.Decide && symbol == nil {
		respondErr(c, badRequest("decide needs a symbol — it asks about one instrument"))
		return
	}
	if symbol != nil {
		// Fail before writing a run row for an instrument that does not exist.
		if _, err := instrumentIDBySymbol(st, *symbol); err != nil {
			respondErr(c, err)
			return
		}
	}
	if st.Manual == nil {
		respondErr(c, badRequest("this server is not running its poll loop, so nothing can be started"))
		return
	}
	id, err := runs.Start(st.Pool, prompt, runs.TriggerManual, symbol)
	if err != nil {
		respondErr(c, internalErr(err))
		return
	}
	symbolValue := ""
	if symbol != nil {
		symbolValue = *symbol
	}
	select {
	case st.Manual <- ManualRequest{RunID: id, Cmd: runs.Manual{Kind: manualKind, Symbol: symbolValue}}:
	default:
		_ = runs.Fail(st.Pool, id, "the poll loop is not listening")
		respondErr(c, badRequest("the poll loop is not listening"))
		return
	}
	c.JSON(http.StatusOK, gin.H{"id": id, "status": "running"})
}

func testNotify(c *gin.Context, st *AppState) {
	notifier, err := notify.FromSettings(st.Pool, st.Cfg.PublicURL)
	if err != nil {
		respondErr(c, badRequest(err.Error()))
		return
	}
	if !notifier.Configured() {
		respondErr(c, badRequest("no notification service is enabled — turn one on first"))
		return
	}
	n := notify.Notification{
		Title:     "stock-predictor · test",
		Body:      "If this arrived on your phone, the channel works.",
		Priority:  notify.PriorityDefault,
		DedupeKey: fmt.Sprintf("test-%d", time.Now().Unix()),
	}
	if err := notifier.Send(n); err != nil {
		respondErr(c, badRequest(err.Error()))
		return
	}
	slog.Info("test notification sent", "channel", notifier.Channel())
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

func nullFloat(v sql.NullFloat64) *float64 {
	if v.Valid {
		return &v.Float64
	}
	return nil
}

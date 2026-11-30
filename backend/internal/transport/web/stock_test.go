package web

import (
	"bytes"
	"strings"
	"testing"

	"github.com/shopspring/decimal"

	"github.com/komonte/Project-ElmanPOS/backend/internal/model"
	"github.com/komonte/Project-ElmanPOS/backend/internal/usecase/reports"
)

func TestRenderStockTable(t *testing.T) {
	e := NewTemplateEngine()
	dec := decimal.RequireFromString
	ptr := func(s string) *decimal.Decimal { d := dec(s); return &d }
	rows := []model.StockRow{
		{ProductID: 1, SKU: "ACEITE-15", Name: "ACEITE", Brand: "COCINERO", SaleType: model.SaleTypeUnit, OnHand: dec("10"),
			Moved: true, AvgCost: ptr("700"), Price: ptr("1210"), VatRate: dec("21")},
		{ProductID: 2, SKU: "JAMON", Name: "JAMON", SaleType: model.SaleTypeWeight, OnHand: dec("0.97"),
			ReorderPoint: dec("1"), Moved: true, Price: ptr("14500"), VatRate: dec("21")},
		{ProductID: 3, SKU: "NUEVO", Name: "NUEVO", SaleType: model.SaleTypeUnit, VatRate: dec("21")},
	}
	v := &reports.StockValue{Rows: rows, Matched: 3, Startup: true, CostTotal: dec("7000"), SaleTotal: dec("10000"),
		ProfitTotal: dec("3000"), NoCost: 1}
	render := func(money bool) string {
		t.Helper()
		lines := make([]stockLine, len(rows))
		for i, r := range rows {
			lines[i] = newStockLine(r, true)
		}
		var buf bytes.Buffer
		if err := e.Render(&buf, "es", "stock_table.gohtml", map[string]any{"Stock": v, "Lines": lines, "Money": money,
			"Limit": reports.StockLimit}); err != nil {
			t.Fatal(err)
		}
		return buf.String()
	}

	t.Run("with prices: totals, values and the missing-cost notice", func(t *testing.T) {
		html := render(true)
		for _, want := range []string{
			`id="stock-total-cost" class="font-display font-bold text-3xl tabular">$ 7.000,00`,
			`id="stock-total-profit" class="font-display font-bold text-3xl tabular">$ 3.000,00`,
			"1 producto con stock no tiene costo",
			"$ 700,00", "$ 1.210,00", "$ 10.000,00", // costo, precio, a la venta sin IVA
			"0,970 kg", "data-low", "Sin contar", "COCINERO",
		} {
			if !strings.Contains(html, want) {
				t.Errorf("missing %q", want)
			}
		}
	})
	t.Run("without prices: only the quantities", func(t *testing.T) {
		html := render(false)
		for _, gone := range []string{"stock-total-cost", "Costo prom.", "$ 700,00", "Ganancia"} {
			if strings.Contains(html, gone) {
				t.Errorf("a user without prices must not see %q", gone)
			}
		}
		if !strings.Contains(html, "0,970 kg") || !strings.Contains(html, ">10<") {
			t.Error("quantities missing")
		}
	})
}

package reports

import (
	"testing"

	"github.com/shopspring/decimal"
)

func TestStockValue(t *testing.T) {
	f := newFixture(t)
	store := f.id(t, `SELECT store_id FROM cash_registers WHERE id = $1;`, f.register)
	cat := f.id(t, `SELECT category_id FROM products WHERE id = $1;`, f.unit) // IVA 21 %
	// Un movimiento necesita de dónde viene y quién lo hizo: un conteo.
	count := f.id(t, `INSERT INTO stock_counts (store_id) VALUES ($1) RETURNING id;`, store)
	user := f.id(t, `SELECT id FROM users ORDER BY id LIMIT 1;`)
	mk := func(sku, stock, rp string, cost, price any, moved bool) int64 {
		id := f.id(t, `INSERT INTO products (sku, name, category_id, reorder_point) VALUES ($1, $1, $2, $3) RETURNING id;`, sku, cat, rp)
		f.exec(t, `INSERT INTO stock_balances (product_id, store_id, quantity, updated_at) VALUES ($1, $2, $3, now());`, id, store, stock)
		if cost != nil {
			f.exec(t, `INSERT INTO product_costs (product_id, unit_cost, avg_cost, valid_from) VALUES ($1, $2, $2, now());`, id, cost)
		}
		if price != nil {
			f.exec(t, `INSERT INTO prices (product_id, unit_price, valid_from) VALUES ($1, $2, now());`, id, price)
		}
		if moved {
			f.exec(t, `INSERT INTO stock_movements (product_id, store_id, movement_type, quantity, unit_cost, count_id, performed_by)
				VALUES ($1, $2, 'ADJUSTMENT', 1, 0, $3, $4);`, id, store, count, user)
		}
		return id
	}
	mk("TEST-SV-FULL", "10", "0", "700", "1210", true) // 10 × 700 = 7000; 10 × 1000 = 10000
	mk("TEST-SV-NOCOST", "3", "0", nil, "121", true)
	mk("TEST-SV-NOPRICE", "2", "0", "50", nil, true)
	mk("TEST-SV-OUT", "0", "0", "10", "20", true)
	mk("TEST-SV-LOW", "1", "5", "10", "20", true)
	mk("TEST-SV-NEW", "0", "0", nil, nil, false) // nunca se movió

	dec := decimal.RequireFromString
	t.Run("totals only from products with cost and price", func(t *testing.T) {
		v, err := f.svc.Stock(f.ctx, "TEST-SV-", StockAll, false)
		if err != nil {
			t.Fatal(err)
		}
		if v.Matched != 6 || len(v.Rows) != 6 {
			t.Fatalf("matched %d, rows %d", v.Matched, len(v.Rows))
		}
		// FULL 7000 / 10000 y LOW 10 / 16,53 (20 / 1,21 = 16,528…).
		if !v.CostTotal.Equal(dec("7010")) || !v.SaleTotal.Equal(dec("10016.53")) || !v.ProfitTotal.Equal(dec("3006.53")) {
			t.Errorf("totals: cost %s, sale %s, profit %s", v.CostTotal, v.SaleTotal, v.ProfitTotal)
		}
		if v.NoCost != 1 || v.NoPrice != 1 {
			t.Errorf("no cost %d, no price %d", v.NoCost, v.NoPrice)
		}
	})
	t.Run("search by barcode", func(t *testing.T) {
		id := mk("TEST-SV-CODE", "1", "0", nil, nil, true)
		f.exec(t, `INSERT INTO product_codes (product_id, code_type, code) VALUES ($1, 'EAN13', '7790000000017');`, id)
		v, err := f.svc.Stock(f.ctx, "7790000000017", StockAll, false)
		if err != nil {
			t.Fatal(err)
		}
		if len(v.Rows) != 1 || v.Rows[0].ProductID != id {
			t.Errorf("rows: %+v", v.Rows)
		}
	})
	t.Run("out of stock: in startup mode, not counted is not out", func(t *testing.T) {
		names := func(startup bool, filter string) []string {
			v, err := f.svc.Stock(f.ctx, "TEST-SV-", filter, startup)
			if err != nil {
				t.Fatal(err)
			}
			var out []string
			for _, r := range v.Rows {
				out = append(out, r.Name)
			}
			return out
		}
		if got := names(true, StockOut); len(got) != 1 || got[0] != "TEST-SV-OUT" {
			t.Errorf("startup out: %v", got)
		}
		if got := names(false, StockOut); len(got) != 2 {
			t.Errorf("normal out: %v", got)
		}
		if got := names(false, StockLow); len(got) != 1 || got[0] != "TEST-SV-LOW" {
			t.Errorf("low: %v", got)
		}
	})
}

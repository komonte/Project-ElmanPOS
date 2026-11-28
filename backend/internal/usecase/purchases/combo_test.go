package purchases

import (
	"errors"
	"testing"

	"github.com/komonte/Project-ElmanPOS/backend/internal/model"
)

// Comprar combos (PR13): el renglón del combo entra repartido en sus
// componentes, con el costo repartido.
func TestReceiveCombo(t *testing.T) {
	f := newFixture(t)
	suelto := f.newProduct(t, "SUELTO TEST PURCHASES", `'UNIT', 'UNIT', FALSE, 30, TRUE`)
	atado := f.newProduct(t, "ATADO TEST PURCHASES", `'COMPOSITE', 'UNIT', FALSE, 30, TRUE`)
	f.exec(t, `INSERT INTO product_components (pack_id, component_id, quantity) VALUES ($1, $2, 20);`, atado, suelto)

	// 2 atados a $ 2.000 = 40 sueltos a $ 100.
	res := f.receive(t, "4000", line(atado, "2", "2000"))
	if len(res.Purchase.Items) != 1 || res.Purchase.Items[0].ProductID != suelto ||
		!res.Purchase.Items[0].Quantity.Equal(dec("40")) || !res.Purchase.Items[0].UnitCost.Equal(dec("100")) {
		t.Fatalf("items: %+v", res.Purchase.Items[0])
	}
	if got := f.balance(t, suelto); !got.Equal(dec("40")) {
		t.Errorf("suelto stock %s, want 40", got)
	}
	if got := f.balance(t, atado); !got.IsZero() {
		t.Errorf("atado stock %s, want 0", got)
	}
	if !res.TotalDifference.IsZero() {
		t.Errorf("total difference %s", res.TotalDifference)
	}

	// Dos componentes: el costo se reparte según su costo promedio.
	caramelo := f.newProduct(t, "CARAMELO TEST PURCHASES", `'UNIT', 'UNIT', FALSE, 30, TRUE`)
	chicle := f.newProduct(t, "CHICLE TEST PURCHASES", `'UNIT', 'UNIT', FALSE, 30, TRUE`)
	f.exec(t, `INSERT INTO product_costs (product_id, unit_cost, avg_cost, valid_from) VALUES ($1, 10, 10, now()), ($2, 30, 30, now());`,
		caramelo, chicle)
	bolsa := f.newProduct(t, "BOLSA TEST PURCHASES", `'COMPOSITE', 'UNIT', FALSE, 30, TRUE`)
	f.exec(t, `INSERT INTO product_components (pack_id, component_id, quantity) VALUES ($1, $2, 10), ($1, $3, 10);`,
		bolsa, caramelo, chicle)
	// Bolsa a $ 800: caramelos pesan 100, chicles 300 → 200 y 600 → $ 20 y $ 60 c/u.
	res = f.receive(t, "800", line(bolsa, "1", "800"))
	costs := map[int64]string{}
	for _, it := range res.Purchase.Items {
		costs[it.ProductID] = it.UnitCost.String()
	}
	if costs[caramelo] != "20" || costs[chicle] != "60" {
		t.Errorf("costs %v, want 20 and 60", costs)
	}

	// Un componente con lotes: se recibe aparte.
	queso := f.newProduct(t, "QUESO COMBO TEST PURCHASES", `'UNIT', 'UNIT', TRUE, 30, TRUE`)
	picada := f.newProduct(t, "PICADA TEST PURCHASES", `'COMPOSITE', 'UNIT', FALSE, 30, TRUE`)
	f.exec(t, `INSERT INTO product_components (pack_id, component_id, quantity) VALUES ($1, $2, 1);`, picada, queso)
	_, err := f.svc.Receive(f.ctx, f.userID, &model.Purchase{SupplierID: f.supplierID, Total: dec("1"),
		Items: []*model.PurchaseItem{line(picada, "1", "1")}})
	if !errors.Is(err, ErrComboBatches) {
		t.Errorf("batches: err %v", err)
	}
}

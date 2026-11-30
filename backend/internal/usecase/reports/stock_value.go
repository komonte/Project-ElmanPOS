package reports

import (
	"context"
	"strings"

	"github.com/shopspring/decimal"

	"github.com/komonte/Project-ElmanPOS/backend/internal/model"
	"github.com/komonte/Project-ElmanPOS/backend/internal/store/postgres"
)

// Filtros de la pantalla Stock.
const (
	StockAll = ""    // todos
	StockOut = "out" // contados y sin stock
	StockLow = "low" // en el punto de pedido o por debajo
)

// StockLimit es cuántas filas se muestran como mucho; los totales cuentan
// todas las que coinciden con la búsqueda y el filtro.
const StockLimit = 200

// StockValue es la pantalla Stock: cuánto hay de cada producto y, para
// quien ve los costos, cuánto vale.
//
// Decisiones (2026-11-29):
//   - El valor a la venta y la ganancia van sin IVA: el IVA no es del
//     negocio. Precio $ 1.210 con IVA 21 % y costo $ 700: $ 1.000 a la
//     venta y $ 300 de ganancia.
//   - El costo es el promedio ponderado vigente (F-04).
//   - Un producto con stock y sin costo (o sin precio) no suma en ninguno
//     de los totales: se cuenta aparte, para avisar.
//   - En modo arranque, un producto que nunca se movió no se contó: no
//     entra en "sin stock".
type StockValue struct {
	Rows    []model.StockRow // hasta StockLimit
	Matched int              // filas que coinciden (Rows puede tener menos)
	Startup bool

	// Totales de los productos con stock, costo y precio.
	CostTotal   decimal.Decimal // al costo, sin IVA
	SaleTotal   decimal.Decimal // a la venta, sin IVA
	ProfitTotal decimal.Decimal // SaleTotal - CostTotal
	NoCost      int             // con stock y sin costo: no suman
	NoPrice     int             // con stock y sin precio: no suman
}

// Stock arma la pantalla Stock. q busca por nombre, código interno o
// código de barras; filter es StockAll, StockOut o StockLow.
func (s *Service) Stock(ctx context.Context, q, filter string, startup bool) (*StockValue, error) {
	all, err := postgres.NewReportStore(s.db).Stock(ctx, strings.TrimSpace(q))
	if err != nil {
		return nil, err
	}
	out := &StockValue{Startup: startup}
	for _, r := range all {
		switch filter {
		case StockOut:
			if !r.Counted(startup) || r.OnHand.IsPositive() {
				continue
			}
		case StockLow:
			if !r.Counted(startup) || !r.Low() {
				continue
			}
		}
		out.Matched++
		if len(out.Rows) < StockLimit {
			out.Rows = append(out.Rows, r)
		}
		if !r.OnHand.IsPositive() {
			continue
		}
		cost, okC := r.CostValue()
		sale, okS := r.SaleValue()
		if !okC {
			out.NoCost++
		}
		if !okS {
			out.NoPrice++
		}
		// Los tres totales salen de los mismos productos, así costo +
		// ganancia da lo que vale a la venta.
		if okC && okS {
			out.CostTotal = out.CostTotal.Add(cost)
			out.SaleTotal = out.SaleTotal.Add(sale)
			out.ProfitTotal = out.ProfitTotal.Add(sale.Sub(cost))
		}
	}
	return out, nil
}

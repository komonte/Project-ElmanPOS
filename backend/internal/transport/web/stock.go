package web

import (
	"net/http"

	"github.com/shopspring/decimal"

	"github.com/komonte/Project-ElmanPOS/backend/internal/model"
	"github.com/komonte/Project-ElmanPOS/backend/internal/usecase/reports"
)

// Pantalla Stock: cuánto hay de cada producto, para todos los que entran.
// Las columnas de plata (costo, valor y ganancia) solo para quien pone
// precios (PermPrices): el costo no queda a la vista en la caja.

// stockLine es una fila de la tabla, con lo que el template no puede
// calcular (los métodos de StockRow devuelven dos valores).
type stockLine struct {
	model.StockRow
	Counted  bool            // en modo arranque, si ya se contó
	Weight   bool            // en kg
	Low      bool            // en el punto de pedido o por debajo
	HasCost  bool            // tiene costo y stock: CostValue vale
	HasPrice bool            // tiene precio y stock: SaleValue vale
	CostNow  decimal.Decimal // el costo promedio (0 si AvgCost es nil)
	PriceNow decimal.Decimal // el precio (0 si Price es nil)
	CostVal  decimal.Decimal
	SaleVal  decimal.Decimal
	Profit   decimal.Decimal
}

func newStockLine(r model.StockRow, startup bool) stockLine {
	l := stockLine{StockRow: r, Counted: r.Counted(startup), Weight: r.SaleType == model.SaleTypeWeight}
	l.Low = l.Counted && r.Low()
	if r.AvgCost != nil {
		l.CostNow = *r.AvgCost
	}
	if r.Price != nil {
		l.PriceNow = *r.Price
	}
	l.CostVal, l.HasCost = r.CostValue()
	l.SaleVal, l.HasPrice = r.SaleValue()
	l.Profit, _ = r.Profit()
	return l
}

// StockPage handles GET /stock[?q=...&filter=out|low]. Con htmx (el
// buscador y el filtro) devuelve solo la tabla.
func (h *WebHandler) StockPage(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	q, filter := r.FormValue("q"), r.FormValue("filter")
	if filter != reports.StockOut && filter != reports.StockLow {
		filter = reports.StockAll
	}
	startup := false
	if h.settings != nil {
		if st, err := h.settings.Get(ctx); err == nil {
			startup = st.StartupMode
		}
	}
	v, err := h.reports.Stock(ctx, q, filter, startup)
	if err != nil {
		http.Error(w, h.errMsg(r, err), http.StatusInternalServerError)
		return
	}
	lines := make([]stockLine, len(v.Rows))
	for i, row := range v.Rows {
		lines[i] = newStockLine(row, startup)
	}
	data := map[string]any{"Stock": v, "Lines": lines, "Query": q, "Filter": filter,
		"Money": can(r, model.PermPrices), "Limit": reports.StockLimit}
	if r.Header.Get("HX-Request") != "" {
		h.renderPartial(w, r, "stock_table.gohtml", data)
		return
	}
	data["Section"], data["TitleKey"] = "stock", "stock.title"
	h.render(w, r, "stock.gohtml", data)
}

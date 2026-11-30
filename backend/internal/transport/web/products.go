package web

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"

	"github.com/komonte/Project-ElmanPOS/backend/internal/i18n"
	"github.com/komonte/Project-ElmanPOS/backend/internal/model"
	"github.com/komonte/Project-ElmanPOS/backend/internal/service"
	"github.com/komonte/Project-ElmanPOS/backend/internal/transport"
	"github.com/komonte/Project-ElmanPOS/backend/internal/usecase/createproduct"
	"github.com/komonte/Project-ElmanPOS/backend/internal/usecase/prices"
	"github.com/komonte/Project-ElmanPOS/backend/internal/usecase/productcodes"
	"github.com/shopspring/decimal"
)

// Pantalla de productos. Igual que categorías (lista, búsqueda, panel con
// formulario, desactivar / reactivar, borrar). El formulario elige categoría,
// marca y proveedor entre los activos, más el actual aunque esté inactivo.

// productOption es una opción de un <select> del formulario.
type productOption struct {
	ID       int64
	Label    string
	Selected bool
	Inactive bool
	TaxID    int64 // solo en las categorías padre de una categoría nueva
	// VatNote dice qué incluye el precio de venta con el IVA de esta
	// categoría (o de este impuesto): la etiqueta del precio en el alta.
	VatNote string
}

// activeOptions arma las opciones de un <select> de una tabla maestra: las
// activas más la actual aunque esté inactiva (si no, se perdería al guardar;
// el store deja conservarla). fields saca id, nombre y si está activa.
func activeOptions[T any](list []*T, current *int64, fields func(*T) (int64, string, bool)) []productOption {
	opts := make([]productOption, 0, len(list))
	for _, x := range list {
		id, name, active := fields(x)
		isCurrent := current != nil && *current == id
		if !active && !isCurrent {
			continue
		}
		opts = append(opts, productOption{ID: id, Label: name, Selected: isCurrent, Inactive: !active})
	}
	return opts
}

func supplierOptions(suppliers []*model.Supplier, current *int64) []productOption {
	return activeOptions(suppliers, current, func(s *model.Supplier) (int64, string, bool) {
		return s.ID, s.Name, s.IsActive
	})
}

// productCategoryOptions muestra cada categoría con su camino completo
// ("Almacen › Varios"), ordenadas por camino: un mismo nombre puede estar en
// dos lugares del árbol.
func productCategoryOptions(all []*model.Category, current int64) []productOption {
	paths := categoryPaths(all)
	opts := activeOptions(all, &current, func(c *model.Category) (int64, string, bool) {
		return c.ID, paths[c.ID], c.IsActive
	})
	sort.SliceStable(opts, func(i, j int) bool {
		return strings.ToLower(opts[i].Label) < strings.ToLower(opts[j].Label)
	})
	return opts
}

// priceVatNote dice qué incluye el precio de venta con una tasa de IVA: "IVA
// 21 % incluido", o "sin IVA" con tasa 0. Los precios siempre son lo que paga
// el cliente; el IVA de la venta sale de adentro (ver model.SaleItem).
func priceVatNote(lang string, rate decimal.Decimal) string {
	if !rate.IsPositive() {
		return i18n.T(lang, "product.price_vat_none")
	}
	return fmt.Sprintf(i18n.T(lang, "product.price_vat_included"), formatPercent(lang, rate))
}

// taxRates arma id → tasa, para poner la nota del precio en cada opción.
func taxRates(taxes []*model.Tax) map[int64]decimal.Decimal {
	rates := make(map[int64]decimal.Decimal, len(taxes))
	for _, t := range taxes {
		rates[t.ID] = t.Rate
	}
	return rates
}

// withCategoryVatNotes pone en cada opción de categoría la nota del precio
// según su IVA. opts sale de productCategoryOptions (mismos ID que all).
func withCategoryVatNotes(lang string, opts []productOption, all []*model.Category, rates map[int64]decimal.Decimal) []productOption {
	taxOf := make(map[int64]int64, len(all))
	for _, c := range all {
		taxOf[c.ID] = c.TaxID
	}
	for i := range opts {
		if rate, ok := rates[taxOf[opts[i].ID]]; ok {
			opts[i].VatNote = priceVatNote(lang, rate)
		}
	}
	return opts
}

// categoryVatNote es la nota del precio para una categoría guardada (la
// sección de precio al editar). Vacía si no se pudo leer: la etiqueta queda
// sin nota, no es un error de la pantalla.
func (h *WebHandler) categoryVatNote(ctx context.Context, categoryID int64) string {
	c, err := h.categorySvc.GetByID(ctx, categoryID)
	if err != nil {
		return ""
	}
	t, err := h.taxSvc.GetByID(ctx, c.TaxID)
	if err != nil {
		return ""
	}
	return priceVatNote(transport.GetLocale(ctx), t.Rate)
}

// categoryTaxID es el impuesto de una categoría de la lista (0 si no está).
func categoryTaxID(all []*model.Category, id int64) int64 {
	for _, c := range all {
		if c.ID == id {
			return c.TaxID
		}
	}
	return 0
}

// initialVatNote es la nota con la que se dibuja la etiqueta del precio en el
// alta (al volver con un error ya hay algo elegido): el impuesto de la
// categoría nueva si está abierta, si no la categoría elegida. Vacía: la
// etiqueta lleva el texto general. Después la cambia el navegador
// (productPriceVat en base.gohtml).
func initialVatNote(data map[string]any) string {
	if _, open := data["NewCategory"]; open {
		for _, o := range data["Taxes"].([]productOption) {
			if o.Selected {
				return o.VatNote
			}
		}
		return ""
	}
	for _, o := range data["Categories"].([]productOption) {
		if o.Selected {
			return o.VatNote
		}
	}
	return ""
}

// newCategoryParentOptions son las categorías que pueden ser padre de una
// categoría nueva: solo las activas (el store rechaza un padre inactivo), con
// su camino y su impuesto, para precargar el de la nueva.
func newCategoryParentOptions(all []*model.Category, selected *int64) []productOption {
	opts := productCategoryOptions(all, 0)
	taxes := make(map[int64]int64, len(all))
	for _, c := range all {
		taxes[c.ID] = c.TaxID
	}
	active := opts[:0]
	for _, o := range opts {
		if o.Inactive {
			continue
		}
		o.TaxID = taxes[o.ID]
		o.Selected = selected != nil && *selected == o.ID
		active = append(active, o)
	}
	return active
}

// newCategoryFromForm lee la categoría nueva del alta (nil si no se pidió).
// Un número mal escrito queda en 0 y Validate lo rechaza.
func newCategoryFromForm(r *http.Request) *model.Category {
	if r.FormValue("category_new") != "1" {
		return nil
	}
	taxID, _ := strconv.ParseInt(r.FormValue("new_category_tax_id"), 10, 64)
	return &model.Category{
		Name:     r.FormValue("new_category_name"),
		ParentID: optionalID(r.FormValue("new_category_parent_id")),
		TaxID:    taxID,
	}
}

// parseFormDecimal lee un número del formulario. Acepta coma decimal
// ("2,5"), que es como se escribe acá. Vacío es cero.
func parseFormDecimal(s string) (decimal.Decimal, bool) {
	s = strings.ReplaceAll(strings.TrimSpace(s), ",", ".")
	if s == "" {
		return decimal.Zero, true
	}
	d, err := decimal.NewFromString(s)
	if err != nil {
		return decimal.Zero, false
	}
	return d, true
}

// optionalID lee un <select> opcional: vacío es "sin dato" (nil). Un número
// mal escrito queda en 0, y Validate() lo rechaza.
func optionalID(s string) *int64 {
	if s == "" {
		return nil
	}
	id, _ := strconv.ParseInt(s, 10, 64)
	return &id
}

// productFromForm copia los campos del formulario a p. Si un número está mal
// escrito devuelve la clave i18n del error ("" si están todos bien); los
// demás campos se copian igual, así el formulario vuelve con lo escrito.
func productFromForm(r *http.Request, p *model.Product) string {
	p.SKU = r.FormValue("sku")
	p.Name = r.FormValue("name")
	p.Description = r.FormValue("description")
	p.CategoryID, _ = strconv.ParseInt(r.FormValue("category_id"), 10, 64)
	p.BrandID = optionalID(r.FormValue("brand_id"))
	// La marca se elige con un buscador: brand_q es el texto escrito y
	// brand_id la que se eligió de la lista. Si hay texto pero no se eligió
	// ninguna, se avisa en vez de guardar el producto sin marca sin querer.
	// brand_new es una marca a crear (solo en el alta): también vale.
	brandTyped := strings.TrimSpace(r.FormValue("brand_q")) != "" &&
		strings.TrimSpace(r.FormValue("brand_new")) == ""
	p.PreferredSupplierID = optionalID(r.FormValue("preferred_supplier_id"))
	p.SaleType = model.SaleType(r.FormValue("sale_type"))
	p.MeasureUnit = model.MeasureUnit(r.FormValue("measure_unit"))
	// Un checkbox sin tildar no viene en el formulario.
	p.ControlsBatches = r.FormValue("controls_batches") != ""
	p.IsConsignment = r.FormValue("is_consignment") != ""

	errKey := ""
	if brandTyped && p.BrandID == nil {
		errKey = "error.product_brand_pick"
	}
	if d, ok := parseFormDecimal(r.FormValue("reorder_point")); ok {
		p.ReorderPoint = d
	} else if errKey == "" {
		errKey = "error.product_reorder_point"
	}

	p.MaxStock = nil // vacío: sin tope
	if v := strings.TrimSpace(r.FormValue("max_stock")); v != "" {
		if d, ok := parseFormDecimal(v); ok {
			p.MaxStock = &d
		} else if errKey == "" {
			errKey = "error.product_max_stock"
		}
	}

	if d, ok := parseFormDecimal(r.FormValue("margin_percent")); ok {
		p.MarginPercent = d
	} else if errKey == "" {
		errKey = "error.product_margin"
	}

	p.ShelfLifeDays = nil // vacío: sin dato
	if v := strings.TrimSpace(r.FormValue("shelf_life_days")); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			p.ShelfLifeDays = &n // el rango lo revisa Validate
		} else if errKey == "" {
			errKey = "error.product_shelf_life"
		}
	}
	return errKey
}

// renderProductForm dibuja el panel con el formulario. Arma las opciones de
// los <select> cada vez, también al volver con un error.
func (h *WebHandler) renderProductForm(w http.ResponseWriter, r *http.Request, p *model.Product, errMsg string) {
	h.renderPartial(w, r, "product_form.gohtml", h.productFormData(r, p, errMsg))
}

// productFormData arma los datos del formulario. Si falla una lectura, el
// error va en "Error" y el formulario se dibuja igual (con lo que haya).
// Compras y conteos la usan para el alta desde un renglón (ver PickerQuickProductForm).
func (h *WebHandler) productFormData(r *http.Request, p *model.Product, errMsg string) map[string]any {
	ctx := r.Context()
	data := map[string]any{"Product": p, "Error": errMsg}
	// Alta: si vuelve con un error, conserva el código de barras escrito.
	// Edición: los códigos van en su propia sección (product_codes.gohtml).
	if p.ID == 0 {
		data["Barcode"] = r.FormValue("barcode")
		data["BrandNew"] = r.FormValue("brand_new")
		data["Price"] = r.FormValue("price") // el precio de venta, solo en el alta
	} else {
		codes, err := h.productCodes.List(ctx, p.ID)
		if err != nil {
			data["Error"] = h.errMsg(r, err)
			return data
		}
		data["Codes"] = codes
		if p.SaleType == model.SaleTypeComposite && h.combos != nil {
			comps, err := h.combos.List(ctx, p.ID)
			if err != nil {
				data["Error"] = h.errMsg(r, err)
				return data
			}
			data["Components"] = comps
		}
		history, err := h.prices.History(ctx, p.ID)
		if err != nil {
			data["Error"] = h.errMsg(r, err)
			return data
		}
		data["Prices"] = recentPrices(history)
		data["OpenPriceAllowed"] = prices.OpenPriceAllowed(p)
		costData, err := h.productCostsData(ctx, p.ID)
		if err != nil {
			data["Error"] = h.errMsg(r, err)
			return data
		}
		costData["Can"] = requestCan(r)
		data["CostData"] = costData
	}

	categories, err := h.categorySvc.GetAllIncludingInactive(ctx)
	if err != nil {
		data["Error"] = h.errMsg(r, err)
		return data
	}
	// La marca no es un <select>: con miles de marcas se busca (ver
	// ProductsBrandOptions). Solo hace falta el nombre de la actual.
	if p.BrandID != nil {
		if b, err := h.brandSvc.GetByID(ctx, *p.BrandID); err == nil {
			data["BrandName"] = b.Name
			data["BrandInactive"] = !b.IsActive
		}
	}
	suppliers, err := h.supplierSvc.GetAllIncludingInactive(ctx)
	if err != nil {
		data["Error"] = h.errMsg(r, err)
		return data
	}

	taxes, err := h.taxSvc.GetAllIncludingInactive(ctx)
	if err != nil {
		data["Error"] = h.errMsg(r, err)
		return data
	}
	lang := transport.GetLocale(ctx)
	rates := taxRates(taxes)
	data["Categories"] = withCategoryVatNotes(lang, productCategoryOptions(categories, p.CategoryID), categories, rates)
	if p.ID != 0 {
		// Editar: la sección de precio dice qué IVA incluye el precio nuevo.
		data["VatNote"] = priceVatNote(lang, rates[categoryTaxID(categories, p.CategoryID)])
	}
	if p.ID == 0 {
		// Alta: la categoría se puede crear ahí mismo (nombre, padre e IVA).
		// Si vuelve con un error, el subformulario sigue abierto con lo escrito.
		nc := newCategoryFromForm(r)
		var parentID, taxID *int64
		if nc != nil {
			parentID, taxID = nc.ParentID, &nc.TaxID
			data["NewCategory"] = nc
		}
		data["CategoryParents"] = newCategoryParentOptions(categories, parentID)
		taxOpts := activeOptions(taxes, taxID, func(t *model.Tax) (int64, string, bool) {
			return t.ID, t.Name, t.IsActive
		})
		for i := range taxOpts {
			taxOpts[i].VatNote = priceVatNote(lang, rates[taxOpts[i].ID])
		}
		data["Taxes"] = taxOpts
		data["VatNote"] = initialVatNote(data)
	}
	data["Suppliers"] = supplierOptions(suppliers, p.PreferredSupplierID)
	// Todos, también combo: se crea vacío y sus componentes se cargan al
	// editarlo (F-05); hasta entonces la caja no lo vende.
	data["SaleTypes"] = model.SaleTypes
	data["MeasureUnits"] = model.MeasureUnits
	return data
}

// productsTableData arma los datos de la tabla (ver adminList).
func (h *WebHandler) productsTableData(r *http.Request) (map[string]any, error) {
	list, total, err := adminList(r, h.productSvc)
	if err != nil {
		return nil, err
	}
	data := map[string]any{"Products": list, "Shown": len(list), "Total": total}
	h.addProductStock(r, data, list)
	return data, nil
}

// productStock es lo que muestra la columna Stock de un producto.
type productStock struct {
	None      bool            // combo o artículo sin registrar: no tiene stock propio
	NotCount  bool            // modo arranque y nunca tuvo un movimiento: no se contó
	OnHand    decimal.Decimal // stock de todos los locales
	Weight    bool            // en kg
	Uncovered decimal.Decimal // vendido sin stock, pendiente de contar
}

// addProductStock pone en data["Stock"] la columna Stock de cada producto
// de la lista. Si no se puede leer, la columna queda vacía (no rompe la
// tabla).
func (h *WebHandler) addProductStock(r *http.Request, data map[string]any, list []*model.Product) {
	if h.reports == nil {
		return
	}
	ctx := r.Context()
	ids := make([]int64, len(list))
	for i, p := range list {
		ids[i] = p.ID
	}
	info, err := h.reports.ProductStock(ctx, ids)
	if err != nil {
		return
	}
	startup := false
	if h.settings != nil {
		if st, err := h.settings.Get(ctx); err == nil {
			startup = st.StartupMode
		}
	}
	pending, _ := h.reports.UnstockedFor(ctx, ids)
	out := make(map[int64]productStock, len(list))
	for _, p := range list {
		ps := productStock{OnHand: info[p.ID].OnHand, Weight: p.SaleType == model.SaleTypeWeight, Uncovered: pending[p.ID]}
		ps.None = p.SaleType == model.SaleTypeComposite || p.OpenPrice
		ps.NotCount = startup && !info[p.ID].Moved
		out[p.ID] = ps
	}
	data["Stock"] = out
}

// ProductsBrandOptions handles GET /products/brand-options: las marcas
// activas que coinciden con lo escrito en el buscador del formulario (hasta
// 20, ver SearchByName). Elegir una inactiva no se ofrece.
//
// En el alta (?new=1) también ofrece crear la marca escrita, si no está
// exacta en la lista (ver newBrandOption).
func (h *WebHandler) ProductsBrandOptions(w http.ResponseWriter, r *http.Request) {
	query := strings.TrimSpace(r.FormValue("brand_q"))
	brands, err := h.brandSvc.SearchByName(r.Context(), query)
	if err != nil {
		h.actionError(w, r, err)
		return
	}
	data := map[string]any{"Brands": brands, "Query": query}
	if r.FormValue("new") == "1" {
		data["NewBrand"] = newBrandOption(query, brands)
	}
	h.renderPartial(w, r, "product_brand_options.gohtml", data)
}

// newBrandOption es el nombre que se ofrece crear ("" si no se ofrece):
// lo escrito, normalizado como se guarda una marca, si es un nombre válido y
// no está exacto entre las encontradas. Las parecidas se muestran arriba, así
// se ve "COCA-COLA" antes de crear "COCA COLA".
func newBrandOption(query string, found []*model.Brand) string {
	b := &model.Brand{Name: query}
	if err := b.Validate(); err != nil {
		return ""
	}
	for _, f := range found {
		if f.Name == b.Name {
			return ""
		}
	}
	return b.Name
}

// ProductsBarcodeCheck handles GET /products/barcode-check: revisa el código
// que se escaneó en el alta, antes de llenar el resto. Si ya es de un
// producto, lo dice y ofrece editarlo (o, desde un renglón de compra o
// conteo, ?for=line, usarlo en el renglón); si está libre, no muestra nada.
// Es solo un aviso: al guardar se vuelve a revisar.
func (h *WebHandler) ProductsBarcodeCheck(w http.ResponseWriter, r *http.Request) {
	forLine := r.FormValue("for") == "line"
	data := map[string]any{"ForLine": forLine}
	if raw := strings.TrimSpace(r.FormValue("barcode")); raw != "" {
		err := h.productCodes.Check(r.Context(), raw)
		var taken *productcodes.CodeTakenError
		switch {
		case errors.As(err, &taken):
			data["OwnerID"] = taken.ProductID
			data["Message"] = fmt.Sprintf(h.tr(r, "product.barcode_exists"), taken.ProductSKU, taken.ProductName)
			// Desde un renglón, solo si lo aceptaría (activo y no combo).
			if forLine {
				if owner, err := h.productSvc.GetByID(r.Context(), taken.ProductID); err == nil &&
					owner.IsActive && owner.SaleType != model.SaleTypeComposite {
					data["Owner"] = owner
				}
			}
		case err != nil:
			data["Message"] = h.errMsg(r, err)
		}
	}
	h.renderPartial(w, r, "product_barcode_check.gohtml", data)
}

// ProductsList handles GET /products
func (h *WebHandler) ProductsList(w http.ResponseWriter, r *http.Request) {
	data, err := h.productsTableData(r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	if r.Header.Get("HX-Request") != "" {
		h.renderPartial(w, r, "product_table.gohtml", data)
		return
	}

	data["Section"] = "products"
	data["TitleKey"] = "product.title"
	// Desde Códigos sin registrar: abre el alta con el código. Solo si es un
	// código de barras válido; si no, la página normal.
	if code, err := model.NormalizeBarcode(r.URL.Query().Get("new_code")); err == nil {
		data["NewCode"] = code
	}
	// Recién creado un combo: abre su edición para cargarle los componentes
	// (ProductsCreate). Un id mal escrito se ignora.
	if id, err := strconv.ParseInt(r.URL.Query().Get("new_combo"), 10, 64); err == nil && id > 0 {
		data["NewComboID"] = id
	}
	h.render(w, r, "products.gohtml", data)
}

// ProductsNewForm handles GET /products/new
func (h *WebHandler) ProductsNewForm(w http.ResponseWriter, r *http.Request) {
	h.renderProductForm(w, r, &model.Product{}, "")
}

// ProductsCreate handles POST /products/new. El código de barras es
// opcional: si viene, se guarda junto con el producto en una sola
// transacción (caso de uso createproduct).
func (h *WebHandler) ProductsCreate(w http.ResponseWriter, r *http.Request) {
	product := &model.Product{}
	if err := r.ParseForm(); err != nil {
		h.renderProductForm(w, r, product, h.errMsg(r, err))
		return
	}

	if errKey := productFromForm(r, product); errKey != "" {
		h.renderProductForm(w, r, product, h.tr(r, errKey))
		return
	}
	req, errKey := h.newProductRequest(r, product)
	if errKey != "" {
		h.renderProductForm(w, r, product, h.tr(r, errKey))
		return
	}
	created, err := h.createProduct.Create(r.Context(), req)
	if err != nil {
		h.renderProductForm(w, r, product, h.errMsg(r, err))
		return
	}

	// Un combo sin componentes no se vende, y los componentes se cargan
	// en la edición (necesitan el producto ya creado): la lista vuelve con
	// la edición del combo abierta.
	if created.SaleType == model.SaleTypeComposite {
		w.Header().Set("HX-Redirect", fmt.Sprintf("/products?new_combo=%d", created.ID))
		w.WriteHeader(http.StatusOK)
		return
	}
	w.Header().Set("HX-Redirect", "/products")
	w.WriteHeader(http.StatusOK)
}

// newProductRequest arma el alta (ProductsCreate y el alta rápida de un
// renglón). El precio de venta solo se toma de quien puede poner precios;
// vacío: sin precio. Mal escrito: la clave del error.
func (h *WebHandler) newProductRequest(r *http.Request, product *model.Product) (createproduct.Request, string) {
	req := createproduct.Request{
		Product:     product,
		Barcode:     r.FormValue("barcode"),
		NewBrand:    r.FormValue("brand_new"),
		NewCategory: newCategoryFromForm(r),
	}
	raw := strings.TrimSpace(r.FormValue("price"))
	if raw == "" || !can(r, model.PermPrices) {
		return req, ""
	}
	price, ok := parseFormMoney(raw)
	if !ok {
		return req, "error.price_invalid"
	}
	req.Price, req.By = &price, transport.UserID(r.Context())
	return req, ""
}

// ProductsEditForm handles GET /products/{id}/edit[?new_combo=1]
func (h *WebHandler) ProductsEditForm(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.Error(w, "invalid id", http.StatusBadRequest)
		return
	}

	product, err := h.productSvc.GetByID(r.Context(), id)
	if err != nil {
		http.Error(w, h.errMsg(r, err), http.StatusNotFound)
		return
	}

	data := h.productFormData(r, product, "")
	// new_combo=1: viene del alta de un combo. Avisa que falta cargarle lo
	// que lleva y deja el cursor en el buscador de componentes.
	data["NewCombo"] = r.URL.Query().Get("new_combo") == "1"
	h.renderPartial(w, r, "product_form.gohtml", data)
}

// ProductsUpdate handles POST /products/{id}/edit
func (h *WebHandler) ProductsUpdate(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		h.renderProductForm(w, r, &model.Product{}, h.tr(r, "error.invalid_id"))
		return
	}

	// Se parte del producto guardado: el formulario no trae is_active.
	product, err := h.productSvc.GetByID(ctx, id)
	if err != nil {
		h.renderProductForm(w, r, &model.Product{}, h.errMsg(r, err))
		return
	}

	if err := r.ParseForm(); err != nil {
		h.renderProductForm(w, r, product, h.errMsg(r, err))
		return
	}

	if errKey := productFromForm(r, product); errKey != "" {
		h.renderProductForm(w, r, product, h.tr(r, errKey))
		return
	}
	if _, err := h.productSvc.Update(ctx, id, product); err != nil {
		h.renderProductForm(w, r, product, h.errMsg(r, err))
		return
	}

	w.Header().Set("HX-Redirect", "/products")
	w.WriteHeader(http.StatusOK)
}

// ProductsDelete handles DELETE /products/{id}
func (h *WebHandler) ProductsDelete(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.Error(w, "invalid id", http.StatusBadRequest)
		return
	}

	if err := h.productSvc.Delete(r.Context(), id); err != nil {
		h.actionError(w, r, err)
		return
	}

	h.productsTable(w, r)
}

// ProductsDeactivate handles PATCH /products/{id}/deactivate
func (h *WebHandler) ProductsDeactivate(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.Error(w, "invalid id", http.StatusBadRequest)
		return
	}

	if err := h.productSvc.Deactivate(r.Context(), id); err != nil {
		h.actionError(w, r, err)
		return
	}

	h.productsTable(w, r)
}

// ProductsReactivate handles PATCH /products/{id}/reactivate
func (h *WebHandler) ProductsReactivate(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.Error(w, "invalid id", http.StatusBadRequest)
		return
	}

	if err := h.productSvc.Reactivate(r.Context(), id); err != nil {
		h.actionError(w, r, err)
		return
	}

	h.productsTable(w, r)
}

// productsTable redibuja la tabla después de una acción.
func (h *WebHandler) productsTable(w http.ResponseWriter, r *http.Request) {
	data, err := h.productsTableData(r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	h.renderPartial(w, r, "product_table.gohtml", data)
}

// renderProductCodes redibuja la sección de códigos de un producto, con un
// error (y lo que se escribió) si la acción falló. focus vuelve a poner el
// cursor en el campo: después de agregar, se puede escanear el siguiente.
func (h *WebHandler) renderProductCodes(w http.ResponseWriter, r *http.Request, productID int64, errMsg, value string, focus bool) {
	data := map[string]any{"ProductID": productID, "CodeError": errMsg, "CodeValue": value, "Focus": focus}
	codes, err := h.productCodes.List(r.Context(), productID)
	if err != nil {
		h.actionError(w, r, err)
		return
	}
	data["Codes"] = codes
	h.renderPartial(w, r, "product_codes.gohtml", data)
}

// ProductCodesAdd handles POST /products/{id}/codes. Se guarda al momento,
// sin esperar al "Guardar" del producto (F-02).
func (h *WebHandler) ProductCodesAdd(w http.ResponseWriter, r *http.Request) {
	productID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.Error(w, h.tr(r, "error.invalid_id"), http.StatusBadRequest)
		return
	}
	code := r.FormValue("code")
	if _, err := h.productCodes.Add(r.Context(), productID, code); err != nil {
		// Un producto que no existe (lo borraron con el panel abierto) no
		// tiene sección que redibujar: va como error de acción.
		if errors.Is(err, service.ErrNotFound) || errors.Is(err, service.ErrInvalidID) {
			h.actionError(w, r, err)
			return
		}
		h.renderProductCodes(w, r, productID, h.errMsg(r, err), code, true)
		return
	}
	h.renderProductCodes(w, r, productID, "", "", true)
}

// ProductCodesRemove handles DELETE /products/{id}/codes/{codeID}.
func (h *WebHandler) ProductCodesRemove(w http.ResponseWriter, r *http.Request) {
	productID, err1 := strconv.ParseInt(r.PathValue("id"), 10, 64)
	codeID, err2 := strconv.ParseInt(r.PathValue("codeID"), 10, 64)
	if err1 != nil || err2 != nil {
		http.Error(w, h.tr(r, "error.invalid_id"), http.StatusBadRequest)
		return
	}
	if err := h.productCodes.Remove(r.Context(), productID, codeID); err != nil {
		h.actionError(w, r, err)
		return
	}
	h.renderProductCodes(w, r, productID, "", "", false)
}

// priceHistoryShown es cuántos precios muestra la sección: el vigente y los
// anteriores. La historia completa queda en la DB (y en la API).
const priceHistoryShown = 10

func recentPrices(history []*model.Price) []*model.Price {
	if len(history) > priceHistoryShown {
		return history[:priceHistoryShown]
	}
	return history
}

// renderProductPrices redibuja la sección de precio de un producto, con un
// error (y lo que se escribió) si no se pudo guardar.
func (h *WebHandler) renderProductPrices(w http.ResponseWriter, r *http.Request, productID int64, errMsg, value string) {
	history, err := h.prices.History(r.Context(), productID)
	if err != nil {
		h.actionError(w, r, err)
		return
	}
	data := map[string]any{"ProductID": productID, "Prices": recentPrices(history),
		"PriceError": errMsg, "PriceValue": value}
	if p, err := h.productSvc.GetByID(r.Context(), productID); err == nil {
		data["OpenPrice"], data["OpenPriceAllowed"] = p.OpenPrice, prices.OpenPriceAllowed(p)
		data["VatNote"] = h.categoryVatNote(r.Context(), p.CategoryID)
	}
	h.renderPartial(w, r, "product_prices.gohtml", data)
}

// ProductPricesSet handles POST /products/{id}/prices. Se guarda al momento,
// sin esperar al "Guardar" del producto, y rige desde ya (F-03).
func (h *WebHandler) ProductPricesSet(w http.ResponseWriter, r *http.Request) {
	productID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.Error(w, h.tr(r, "error.invalid_id"), http.StatusBadRequest)
		return
	}
	raw := r.FormValue("unit_price")
	// Vacío no es "cero": parseFormDecimal lo daría por válido, pero un precio
	// en blanco es un error de carga.
	unitPrice, ok := parseFormDecimal(raw)
	if !ok || strings.TrimSpace(raw) == "" {
		h.renderProductPrices(w, r, productID, h.errMsg(r, model.ErrInvalidPrice), raw)
		return
	}
	if _, err := h.prices.Set(r.Context(), transport.UserID(r.Context()), productID, unitPrice); err != nil {
		// Un producto que no existe no tiene sección que redibujar.
		if errors.Is(err, service.ErrNotFound) || errors.Is(err, service.ErrInvalidID) {
			h.actionError(w, r, err)
			return
		}
		h.renderProductPrices(w, r, productID, h.errMsg(r, err), raw)
		return
	}
	h.renderProductPrices(w, r, productID, "", "")
}

// costHistoryShown es cuántos costos muestra la sección, como los precios.
const costHistoryShown = 10

// productCostsData arma los datos de la sección de costo: los últimos costos,
// el margen y el precio sugerido (con IVA, ver costs.Service.SuggestedPrice).
// El margen sale del producto guardado, no del
// formulario: si el formulario vuelve con un error, el margen escrito todavía
// no se guardó y la sugerencia no tiene que cambiar.
func (h *WebHandler) productCostsData(ctx context.Context, productID int64) (map[string]any, error) {
	prod, err := h.productSvc.GetByID(ctx, productID)
	if err != nil {
		return nil, err
	}
	history, err := h.costs.History(ctx, productID)
	if err != nil {
		return nil, err
	}
	if len(history) > costHistoryShown {
		history = history[:costHistoryShown]
	}
	data := map[string]any{"ProductID": productID, "Costs": history, "Margin": prod.MarginPercent}
	if len(history) > 0 {
		price, err := h.costs.SuggestedPrice(ctx, prod, history[0].UnitCost)
		if err != nil {
			return nil, err
		}
		if price != nil {
			data["Suggested"] = price
		}
	}
	return data, nil
}

// renderProductCosts redibuja la sección de costo de un producto, con un error
// (y lo que se escribió) si no se pudo guardar.
func (h *WebHandler) renderProductCosts(w http.ResponseWriter, r *http.Request, productID int64, errMsg, value string) {
	data, err := h.productCostsData(r.Context(), productID)
	if err != nil {
		h.actionError(w, r, err)
		return
	}
	data["CostError"] = errMsg
	data["CostValue"] = value
	h.renderPartial(w, r, "product_costs.gohtml", data)
}

// ProductCostsSet handles POST /products/{id}/costs. Se guarda al momento,
// sin esperar al "Guardar" del producto, y rige desde ya (F-04, carga manual).
func (h *WebHandler) ProductCostsSet(w http.ResponseWriter, r *http.Request) {
	productID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.Error(w, h.tr(r, "error.invalid_id"), http.StatusBadRequest)
		return
	}
	raw := r.FormValue("unit_cost")
	// Vacío no es "cero", igual que en el precio.
	unitCost, ok := parseFormDecimal(raw)
	if !ok || strings.TrimSpace(raw) == "" {
		h.renderProductCosts(w, r, productID, h.errMsg(r, model.ErrInvalidCost), raw)
		return
	}
	if _, err := h.costs.Set(r.Context(), transport.UserID(r.Context()), productID, unitCost); err != nil {
		// Un producto que no existe no tiene sección que redibujar.
		if errors.Is(err, service.ErrNotFound) || errors.Is(err, service.ErrInvalidID) {
			h.actionError(w, r, err)
			return
		}
		h.renderProductCosts(w, r, productID, h.errMsg(r, err), raw)
		return
	}
	h.renderProductCosts(w, r, productID, "", "")
}

// ProductOpenPriceSet handles POST /products/{id}/open-price: open_price=on
// lo marca como artículo sin registrar; sin eso, lo desmarca. Solo el admin
// (permiso prices). Devuelve la sección de precio.
func (h *WebHandler) ProductOpenPriceSet(w http.ResponseWriter, r *http.Request) {
	productID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.Error(w, h.tr(r, "error.invalid_id"), http.StatusBadRequest)
		return
	}
	on := r.FormValue("open_price") == "on"
	if err := h.prices.SetOpenPrice(r.Context(), transport.UserID(r.Context()), productID, on); err != nil {
		if errors.Is(err, service.ErrNotFound) || errors.Is(err, service.ErrInvalidID) {
			h.actionError(w, r, err)
			return
		}
		h.renderProductPrices(w, r, productID, h.errMsg(r, err), "")
		return
	}
	h.renderProductPrices(w, r, productID, "", "")
}

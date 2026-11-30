package web

import (
	"embed"
	"errors"
	"html/template"
	"io"
	"log/slog"
	"strings"

	"github.com/shopspring/decimal"

	"github.com/komonte/Project-ElmanPOS/backend/internal/i18n"
)

//go:embed templates/layouts/*.gohtml templates/pages/*.gohtml templates/partials/*.gohtml
var templateFS embed.FS

const layoutFile = "templates/layouts/base.gohtml"

// pageFiles son las páginas completas. Cada una define el bloque "content"
// que base.gohtml dibuja dentro del layout.
var pageFiles = []string{
	"templates/pages/index.gohtml",
	"templates/pages/brands.gohtml",
	"templates/pages/taxes.gohtml",
	"templates/pages/suppliers.gohtml",
	"templates/pages/categories.gohtml",
	"templates/pages/products.gohtml",
	"templates/pages/purchases.gohtml",
	"templates/pages/counts.gohtml",
	"templates/pages/count_review.gohtml",
	"templates/pages/count_import.gohtml",
	"templates/pages/adjustments.gohtml",
	"templates/pages/cash.gohtml",
	"templates/pages/pos.gohtml",
	"templates/pages/cash_session.gohtml",
	"templates/pages/login.gohtml",
	"templates/pages/forbidden.gohtml",
	"templates/pages/users.gohtml",
	"templates/pages/customers.gohtml",
	"templates/pages/pos_collect.gohtml",
	"templates/pages/returns.gohtml",
	"templates/pages/report_debtors.gohtml",
	"templates/pages/customer_account.gohtml",
	"templates/pages/report_sales.gohtml",
	"templates/pages/report_cash.gohtml",
	"templates/pages/report_rounding.gohtml",
	"templates/pages/report_restock.gohtml",
	"templates/pages/stock.gohtml",
	"templates/pages/report_expiring.gohtml",
	"templates/pages/purchase_history.gohtml",
	"templates/pages/purchase_invoice.gohtml",
	"templates/pages/prices_missing.gohtml",
	"templates/pages/settings.gohtml",
	"templates/pages/report_unstocked.gohtml",
	"templates/pages/report_unregistered.gohtml",
}

// partialFiles son los fragmentos que htmx pide sueltos (tablas, formularios)
// y que las páginas también incluyen.
var partialFiles = []string{
	"templates/partials/nav.gohtml",
	"templates/partials/list_notice.gohtml",
	"templates/partials/brand_form.gohtml",
	"templates/partials/brand_table.gohtml",
	"templates/partials/tax_form.gohtml",
	"templates/partials/tax_table.gohtml",
	"templates/partials/supplier_form.gohtml",
	"templates/partials/supplier_table.gohtml",
	"templates/partials/category_form.gohtml",
	"templates/partials/category_table.gohtml",
	"templates/partials/product_form.gohtml",
	"templates/partials/product_brand_options.gohtml",
	"templates/partials/product_table.gohtml",
	"templates/partials/product_prices.gohtml",
	"templates/partials/product_costs.gohtml",
	"templates/partials/product_codes.gohtml",
	"templates/partials/product_components.gohtml",
	"templates/partials/product_component_options.gohtml",
	"templates/partials/product_barcode_check.gohtml",
	"templates/partials/purchase_form.gohtml",
	"templates/partials/purchase_line.gohtml",
	"templates/partials/purchase_received.gohtml",
	"templates/partials/picker_product_options.gohtml",
	"templates/partials/picker_assign_code.gohtml",
	"templates/partials/picker_assign_code_options.gohtml",
	"templates/partials/picker_script.gohtml",
	"templates/partials/count_sheet.gohtml",
	"templates/partials/count_review_row.gohtml",
	"templates/partials/count_review_summary.gohtml",
	"templates/partials/adjustment_form.gohtml",
	"templates/partials/adjustment_product.gohtml",
	"templates/partials/adjustment_recent.gohtml",
	"templates/partials/pos_options.gohtml",
	"templates/partials/pos_result.gohtml",
	"templates/partials/ticket.gohtml",
	"templates/partials/user_table.gohtml",
	"templates/partials/user_form.gohtml",
	"templates/partials/customer_form.gohtml",
	"templates/partials/customer_table.gohtml",
	"templates/partials/pos_customers.gohtml",
	"templates/partials/user_password.gohtml",
	"templates/partials/report_period.gohtml",
	"templates/partials/priced_table.gohtml",
	"templates/partials/stock_table.gohtml",
}

type TemplateEngine struct {
	// pages[lang]["brands.gohtml"] = layout + parciales + esa página.
	// Cada página tiene su propio conjunto porque todas definen "content":
	// en un conjunto compartido la última pisaría a las demás.
	pages map[string]map[string]*template.Template
	// partials[lang] = solo los parciales, para las respuestas de htmx.
	partials map[string]*template.Template
}

func NewTemplateEngine() *TemplateEngine {
	langs := i18n.SupportedLanguages()
	e := &TemplateEngine{
		pages:    make(map[string]map[string]*template.Template, len(langs)),
		partials: make(map[string]*template.Template, len(langs)),
	}

	for _, lang := range langs {
		funcMap := template.FuncMap{
			"t": func(key string) string {
				return i18n.T(lang, key)
			},
			// dict arma un map para pasarle varios valores a un template
			// interno: (dict "Href" "/brands" "Count" 3).
			"dict": func(kv ...any) map[string]any {
				m := make(map[string]any, len(kv)/2)
				for i := 0; i+1 < len(kv); i += 2 {
					if k, ok := kv[i].(string); ok {
						m[k] = kv[i+1]
					}
				}
				return m
			},
			// money muestra un precio como se lee en el idioma:
			// "$ 1.500,50" en español, "$1,500.50" en inglés.
			"money": func(d decimal.Decimal) string {
				return formatMoney(lang, d)
			},
			// percent muestra un margen como se lee en el idioma: "37,5" en
			// español, "37.5" en inglés.
			"percent": func(d decimal.Decimal) string {
				return formatPercent(lang, d)
			},
			// qty muestra una cantidad contada: "2,5" en español, "2.5" en inglés.
			"qty": func(d decimal.Decimal) string {
				return formatQuantity(lang, d)
			},
			// kg muestra un peso vendido con 3 decimales: "0,970".
			"kg": func(d decimal.Decimal) string {
				return formatKg(lang, d)
			},
			// can dice si el usuario tiene un permiso: (can .Can "void").
			// .Can es canMap; si falta (un parcial dibujado con otros
			// datos), no hay permiso y el botón no aparece.
			"can": func(perms any, p string) bool {
				m, _ := perms.(map[string]bool)
				return m[p]
			},
			// who es el nombre de quién hizo algo (F-13), o "—" si no se
			// sabe (lo de antes del login).
			"who": func(name *string) string {
				if name == nil {
					return "—"
				}
				return *name
			},
			"formatTime":  formatTime,
			"formatClock": formatClock,
			// formatTimePtr es formatTime para una fecha que puede faltar
			// (closed_at): "-" si es nil.
			"formatTimePtr": func(t *string) string {
				if t == nil {
					return formatTime("")
				}
				return formatTime(*t)
			},
		}

		base, err := template.New("").Funcs(funcMap).ParseFS(templateFS, partialFiles...)
		if err != nil {
			slog.Error("ParseFS partials failed", "lang", lang, "error", err)
			continue
		}
		e.partials[lang] = base

		e.pages[lang] = make(map[string]*template.Template, len(pageFiles))
		for _, page := range pageFiles {
			set, err := template.Must(base.Clone()).ParseFS(templateFS, layoutFile, page)
			if err != nil {
				slog.Error("ParseFS page failed", "lang", lang, "page", page, "error", err)
				continue
			}
			name := page[strings.LastIndex(page, "/")+1:]
			e.pages[lang][name] = set
		}
	}

	return e
}

// Render dibuja una página completa (con layout) si name es una página,
// o el parcial suelto si no.
func (e *TemplateEngine) Render(w io.Writer, lang, name string, data map[string]any) error {
	if _, ok := e.partials[lang]; !ok {
		lang = "en"
	}
	if page, ok := e.pages[lang][name]; ok {
		return page.ExecuteTemplate(w, "base.gohtml", data)
	}
	partials, ok := e.partials[lang]
	if !ok {
		return errors.New("no templates for lang: " + lang)
	}
	return partials.ExecuteTemplate(w, name, data)
}

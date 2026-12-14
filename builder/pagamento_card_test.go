package builder_test

import (
	"regexp"
	"strings"
	"testing"

	"github.com/engmarcosdeogenes/nfe-go/builder"
)

func TestPagamento_GrupoCardPorTPag(t *testing.T) {
	casos := []struct {
		nome string
		pag  builder.EntradaPagamento
		card string // trecho esperado de <card>; vazio = sem card
	}{
		{"pix_sem_dados", builder.EntradaPagamento{Forma: "17", Valor: 100}, "<card><tpIntegra>2</tpIntegra></card>"},
		{"pix_integrado", builder.EntradaPagamento{Forma: "17", Valor: 100, TpIntegra: "1", CNPJCredenciadora: "11222333000181", CAut: "ABC123"},
			"<card><tpIntegra>1</tpIntegra><CNPJ>11222333000181</CNPJ><cAut>ABC123</cAut></card>"},
		{"credito_sem_bandeira", builder.EntradaPagamento{Forma: "03", Valor: 100}, "<card><tpIntegra>2</tpIntegra></card>"},
		{"debito_sem_bandeira", builder.EntradaPagamento{Forma: "04", Valor: 100}, "<card><tpIntegra>2</tpIntegra></card>"},
		{"dinheiro", builder.EntradaPagamento{Forma: "01", Valor: 100}, ""},
		{"dinheiro_com_tband", builder.EntradaPagamento{Forma: "01", Valor: 100, TBand: "01"}, ""},
		{"vale_sem_dados", builder.EntradaPagamento{Forma: "10", Valor: 100}, ""},
		{"vale_com_tband", builder.EntradaPagamento{Forma: "10", Valor: 100, TBand: "01"}, "<card><tpIntegra>2</tpIntegra><tBand>01</tBand></card>"},
	}
	for _, c := range casos {
		t.Run(c.nome, func(t *testing.T) {
			e := entradaExemplo()
			e.Pagamento = []builder.EntradaPagamento{c.pag}
			xmlBytes, _, err := builder.Build(e)
			if err != nil {
				t.Fatal(err)
			}
			det := regexp.MustCompile(`<detPag>.*?</detPag>`).FindString(string(xmlBytes))
			t.Log(det)
			if c.card == "" {
				if strings.Contains(det, "<card>") {
					t.Errorf("não devia ter card: %s", det)
				}
				return
			}
			if !strings.Contains(det, c.card) {
				t.Errorf("esperava %s em %s", c.card, det)
			}
		})
	}
}

func TestPagamento_NFCeDinheiroEPix_SoPixTemCard(t *testing.T) {
	e := entradaNFCe()
	e.Pagamento = []builder.EntradaPagamento{{Forma: "01", Valor: 20}, {Forma: "17", Valor: 30}}
	xmlBytes, _, err := builder.Build(e)
	if err != nil {
		t.Fatal(err)
	}
	dets := regexp.MustCompile(`<detPag>.*?</detPag>`).FindAllString(string(xmlBytes), -1)
	if len(dets) != 2 || strings.Contains(dets[0], "<card>") || !strings.Contains(dets[1], "<card><tpIntegra>2</tpIntegra></card>") {
		t.Errorf("detPag inesperado: %v", dets)
	}
}

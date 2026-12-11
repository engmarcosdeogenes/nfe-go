package builder_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/engmarcosdeogenes/nfe-go/builder"
)

// NT 2026.005 v1.01: campos do Simples Nacional no IBS/CBS (tabela 2.3).

// nfSN monta uma NF-e (55) ou NFC-e (65) de 1 item de R$ 100,00 com IBSCBS.
func nfSN(mod, crt, tp, cativ string, ib *builder.EntradaIBSCBS) builder.EntradaNFe {
	e := entradaExemplo()
	if mod == "65" {
		e = entradaNFCe()
		e.Pagamento = []builder.EntradaPagamento{{Forma: "01", Valor: 1000}}
	}
	e.Emitente.CRT, e.Emitente.TpRegimeIBSCBS = crt, tp
	icms := builder.EntradaICMS{CSOSN: "102"}
	if crt == "3" {
		icms = builder.EntradaICMS{CST: "00", Aliq: 12}
	}
	e.Itens = []builder.EntradaItem{{
		CProd: "P1", CEAN: "SEM GTIN", Nome: "ITEM", NCM: "73089090", CFOP: "5102",
		Unidade: "UN", Quantidade: 1, VUnitario: 100, ICMS: icms, CAtivSN: cativ, IBSCBS: ib,
	}}
	return e
}

func ibSN() *builder.EntradaIBSCBS {
	return &builder.EntradaIBSCBS{
		CST: "000", ClassTrib: "000001",
		AliqIBSUF: 0.1, AliqCBS: 0.9, AliqIBSSN: 1.5, AliqCBSSN: 2.5,
	}
}

func buildSN(t *testing.T, e builder.EntradaNFe) string {
	t.Helper()
	b, _, err := builder.Build(e)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	validarXSD(t, b)
	return string(b)
}

func TestSimples_TabelaNT2026005(t *testing.T) {
	const (
		gIBSCBS  = "<gIBSCBS>"
		gIBSSN   = "<gIBSSN><pIBSSN>1.50</pIBSSN><vIBSSN>"
		gCBSSN   = "<gCBSSN><pCBSSN>2.50</pCBSSN><vCBSSN>"
		totSN    = "<total><ICMSTot>"
		regime   = "<tpRegimeIBSCBS>"
		semGIBS  = "<pCBS>0.00</pCBS><vCBS>0.00</vCBS>"
		cativTag = "<cAtivSN>01</cAtivSN>"
	)
	casos := []struct {
		nome, crt, tp          string
		gibscbs, zerada, ibssn bool
		cbssn                  bool
	}{
		{"crt1_tp1", "1", "1", true, false, false, false},
		{"crt2_tp1", "2", "1", true, false, false, false},
		{"crt1_sem_regime_regular", "1", "", false, false, true, true},
		{"crt2_sem_regime_regular", "2", "", true, true, false, true},
		{"crt3_tp2", "3", "2", true, false, true, true},
		{"crt3_tp3", "3", "3", true, false, false, true},
		{"crt3_tp4", "3", "4", true, false, false, false},
		{"crt3_normal", "3", "", true, false, false, false},
	}
	for _, c := range casos {
		for _, mod := range []string{"55", "65"} {
			t.Run(c.nome+"/"+mod, func(t *testing.T) {
				cativ := ""
				if exigeCAtiv(c.crt, c.tp) {
					cativ = "01"
				}
				s := buildSN(t, nfSN(mod, c.crt, c.tp, cativ, ibSN()))
				if got := strings.Contains(s, gIBSCBS); got != c.gibscbs {
					t.Errorf("gIBSCBS presente=%v, quer %v", got, c.gibscbs)
				}
				if got := strings.Contains(s, semGIBS); got != c.zerada {
					t.Errorf("alíquotas zeradas=%v, quer %v", got, c.zerada)
				}
				if got := strings.Contains(s, gIBSSN); got != c.ibssn {
					t.Errorf("gIBSSN presente=%v, quer %v", got, c.ibssn)
				}
				if got := strings.Contains(s, gCBSSN); got != c.cbssn {
					t.Errorf("gCBSSN presente=%v, quer %v", got, c.cbssn)
				}
				if got := strings.Contains(s, "<gTribSN><gIBSSN>") || strings.Contains(s, "<gTribSN><gCBSSN>"); got != c.cbssn {
					t.Errorf("gTribSN presente=%v, quer %v", got, c.cbssn)
				}
				if got := strings.Contains(s, "<gTribSN><vIBSSN>"); got != c.cbssn {
					t.Errorf("total gTribSN presente=%v, quer %v", got, c.cbssn)
				}
				if got := strings.Contains(s, regime+c.tp+"</tpRegimeIBSCBS>"); got != (c.tp != "") {
					t.Errorf("tpRegimeIBSCBS presente=%v", got)
				}
				if got := strings.Contains(s, cativTag); got != (cativ != "") {
					t.Errorf("cAtivSN presente=%v", got)
				}
			})
		}
	}
}

func exigeCAtiv(crt, tp string) bool {
	return crt == "1" || crt == "2" || (crt == "3" && tp != "" && tp != "1")
}

// Posição no schema: tpRegimeIBSCBS logo após CRT, cAtivSN logo após indTot.
func TestSimples_OrdemDosCampos(t *testing.T) {
	s := buildSN(t, nfSN("55", "1", "1", "90", ibSN()))
	for _, par := range []string{"</CRT><tpRegimeIBSCBS>1</tpRegimeIBSCBS>", "</indTot><cAtivSN>90</cAtivSN>"} {
		if !strings.Contains(s, par) {
			t.Errorf("faltou %q", par)
		}
	}
}

func TestSimples_ValoresETotais(t *testing.T) {
	// CRT 3 tp 2: vBC = 100,00 (sem PIS/COFINS/ICMS deduz: ICMS 12 + PIS/COFINS), conferido pelo item.
	e := nfSN("55", "3", "2", "01", ibSN())
	e.Itens = append(e.Itens, e.Itens[0])
	e.Itens[1].VUnitario = 33.33
	s := buildSN(t, e)
	if strings.Count(s, "<gTribSN><gIBSSN>") != 2 {
		t.Fatalf("esperava gTribSN nos 2 itens")
	}
	i := strings.Index(s, "<IBSCBSTot>")
	tot := s[i:]
	if !strings.Contains(tot, "<gTribSN><vIBSSN>") || !strings.Contains(tot, "</vCBSSN></gTribSN></IBSCBSTot>") {
		t.Errorf("total gTribSN ausente ou fora do fim de IBSCBSTot: %s", tot)
	}
	// soma dos itens == total (centavos já arredondados por item)
	var vi, vc []string
	for _, p := range strings.Split(s[:i], "<vIBSSN>")[1:] {
		vi = append(vi, p[:strings.Index(p, "<")])
	}
	for _, p := range strings.Split(s[:i], "<vCBSSN>")[1:] {
		vc = append(vc, p[:strings.Index(p, "<")])
	}
	soma := func(v []string) int {
		n := 0
		for _, x := range v {
			var a, b int
			if _, err := fmt.Sscanf(x, "%d.%d", &a, &b); err != nil {
				t.Fatal(err)
			}
			n += a*100 + b
		}
		return n
	}
	if len(vi) != 2 || len(vc) != 2 {
		t.Fatalf("valores por item: %v %v", vi, vc)
	}
	totI := tot[strings.Index(tot, "<vIBSSN>")+8:]
	totC := tot[strings.Index(tot, "<vCBSSN>")+8:]
	var a, b int
	fmt.Sscanf(totI[:strings.Index(totI, "<")], "%d.%d", &a, &b)
	if a*100+b != soma(vi) {
		t.Errorf("vIBSSN total %d != soma %d", a*100+b, soma(vi))
	}
	fmt.Sscanf(totC[:strings.Index(totC, "<")], "%d.%d", &a, &b)
	if a*100+b != soma(vc) {
		t.Errorf("vCBSSN total %d != soma %d", a*100+b, soma(vc))
	}
}

func TestSimples_SemGTribSNNaoTemTotalSN(t *testing.T) {
	for _, c := range [][2]string{{"1", "1"}, {"3", "4"}, {"3", ""}} {
		cativ := ""
		if exigeCAtiv(c[0], c[1]) {
			cativ = "01"
		}
		if s := buildSN(t, nfSN("55", c[0], c[1], cativ, ibSN())); strings.Contains(s, "gTribSN") {
			t.Errorf("CRT %s tp %q: não devia ter gTribSN", c[0], c[1])
		}
	}
}

func TestSimples_CRT1_TotalSoComGTribSN(t *testing.T) {
	s := buildSN(t, nfSN("55", "1", "", "01", ibSN()))
	// CRT 1: vBC = 100,00 -> 1,50% = 1,50 e 2,50% = 2,50.
	if !strings.Contains(s, "<vIBSSN>1.50</vIBSSN></gIBSSN><gCBSSN><pCBSSN>2.50</pCBSSN><vCBSSN>2.50</vCBSSN>") {
		t.Error("valores por item de gTribSN errados")
	}
	if !strings.Contains(s, "<IBSCBSTot><vBCIBSCBS>0.00</vBCIBSCBS><gTribSN><vIBSSN>1.50</vIBSSN><vCBSSN>2.50</vCBSSN></gTribSN>") || strings.Contains(s, "<gIBS>") {
		t.Errorf("IBSCBSTot só com vBCIBSCBS+gTribSN esperado: %s", s[strings.Index(s, "<IBSCBSTot>"):])
	}
}

func TestSimples_MEIsemIBSCBS(t *testing.T) {
	e := nfSN("55", "4", "", "", ibSN())
	e.Itens[0].CAtivSN = ""
	s := buildSN(t, e)
	if strings.Contains(s, "IBSCBS") || strings.Contains(s, "gTribSN") {
		t.Error("MEI não pode ter grupo IBSCBS")
	}
	if !strings.Contains(s, "<CRT>4</CRT>") || !strings.Contains(s, "<CSOSN>102</CSOSN>") {
		t.Error("MEI: CRT 4 com CSOSN esperado")
	}
}

func TestSimples_CST620SemGTribSN(t *testing.T) {
	ib := ibSN()
	ib.CST, ib.ClassTrib = "620", "620001"
	for _, c := range [][2]string{{"1", ""}, {"2", ""}, {"3", "2"}} {
		if s := buildSN(t, nfSN("55", c[0], c[1], "01", ib)); strings.Contains(s, "gTribSN") {
			t.Errorf("CRT %s tp %q: CST 620 não leva gTribSN", c[0], c[1])
		}
	}
}

// Devolução/recusa: Forma espelha o item da nota referenciada (NT §2.4).
func TestSimples_FormaOverride(t *testing.T) {
	ib := ibSN()
	ib.Forma = &builder.FormaIBSCBS{GIBSCBS: true, CBSSN: true} // espelho de um item CRT 3 tp 3
	s := buildSN(t, nfSN("55", "3", "", "", ib))
	if !strings.Contains(s, "<gIBSCBS>") || !strings.Contains(s, "<gCBSSN>") || strings.Contains(s, "<gIBSSN>") {
		t.Error("Forma {GIBSCBS,CBSSN} não respeitada")
	}
	ib2 := ibSN()
	ib2.Forma = &builder.FormaIBSCBS{} // nem gIBSCBS nem gTribSN
	s = buildSN(t, nfSN("55", "3", "", "", ib2))
	if strings.Contains(s, "<gIBSCBS>") || strings.Contains(s, "gTribSN") || !strings.Contains(s, "<cClassTrib>000001</cClassTrib></IBSCBS>") {
		t.Error("Forma vazia deveria emitir só CST/cClassTrib")
	}
	ib3 := ibSN()
	ib3.Forma = &builder.FormaIBSCBS{IBSSN: true}
	if _, _, err := builder.Build(nfSN("55", "1", "", "01", ib3)); err == nil || !strings.Contains(err.Error(), "CBSSN") {
		t.Errorf("IBSSN sem CBSSN deveria falhar: %v", err)
	}
}

func TestSimples_Validacoes(t *testing.T) {
	casos := []struct {
		nome, crt, tp, cativ, quer string
	}{
		{"tp1_com_crt3", "3", "1", "01", "tpRegimeIBSCBS"},
		{"tp2_com_crt1", "1", "2", "01", "tpRegimeIBSCBS"},
		{"tp_invalido", "3", "9", "01", "tpRegimeIBSCBS"},
		{"tp_com_mei", "4", "1", "", "tpRegimeIBSCBS"},
		{"sem_cativ_crt1", "1", "", "", "cAtivSN obrigatório"},
		{"sem_cativ_crt3_tp4", "3", "4", "", "cAtivSN obrigatório"},
		{"cativ_invalido", "1", "", "07", "cAtivSN"},
	}
	for _, c := range casos {
		t.Run(c.nome, func(t *testing.T) {
			_, _, err := builder.Build(nfSN("55", c.crt, c.tp, c.cativ, ibSN()))
			if err == nil || !strings.Contains(err.Error(), c.quer) {
				t.Fatalf("esperava erro com %q, veio %v", c.quer, err)
			}
			if strings.Contains(c.quer, "obrigatório") && !strings.Contains(err.Error(), "item 1") {
				t.Errorf("erro deveria nomear o item: %v", err)
			}
		})
	}
	// CRT 3 sem regime e item sem IBSCBS não exigem cAtivSN.
	if _, _, err := builder.Build(nfSN("55", "1", "", "", nil)); err != nil {
		t.Errorf("item sem IBSCBS não exige cAtivSN: %v", err)
	}
}

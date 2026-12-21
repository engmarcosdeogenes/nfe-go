package builder_test

import (
	"regexp"
	"strings"
	"testing"

	"github.com/engmarcosdeogenes/nfe-go/builder"
)

// PIS/COFINS extintos a partir de 2027 (NT 2025.002): grupos opcionais no item,
// vPIS/vCOFINS do ICMSTot seguem obrigatórios (0.00). A lib só obedece o input.

func pisBuild(t *testing.T, e builder.EntradaNFe) string {
	t.Helper()
	b, _, err := builder.Build(e)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	validarXSD(t, b)
	return string(b)
}

func pisCRT3(p builder.EntradaPISCofins) builder.EntradaNFe {
	e := entradaCRT3()
	it := ibsTaxado("A1", 1, 1000, 0, 18, ibsAliq(0.1, 0.05, 0.9, 0))
	it.PISCofins = p
	e.Itens = []builder.EntradaItem{it}
	e.Pagamento = []builder.EntradaPagamento{{Forma: "01", Valor: 1000}}
	return e
}

var reVBCIBS = regexp.MustCompile(`<gIBSCBS><vBC>([^<]+)</vBC>`)

func vbcIBS(t *testing.T, x string) string {
	t.Helper()
	m := reVBCIBS.FindStringSubmatch(x)
	if m == nil {
		t.Fatal("sem gIBSCBS/vBC")
	}
	return m[1]
}

func temTodos(t *testing.T, x string, trechos ...string) {
	t.Helper()
	for _, s := range trechos {
		if !strings.Contains(x, s) {
			t.Errorf("faltou %s", s)
		}
	}
}

func TestPISCofins_OmitirCRT3(t *testing.T) {
	ref := pisCRT3(builder.EntradaPISCofins{CST: "01", AliqPIS: 0.65, AliqCOFINS: 3})
	xRef := pisBuild(t, ref)
	x := pisBuild(t, pisCRT3(builder.EntradaPISCofins{Omitir: true}))
	if strings.Contains(x, "<PIS>") || strings.Contains(x, "<COFINS>") {
		t.Error("Omitir não pode emitir <PIS>/<COFINS> no item")
	}
	temTodos(t, x, "<vPIS>0.00</vPIS>", "<vCOFINS>0.00</vCOFINS>")
	// 1000 - ICMS 180 = 820; com PIS/COFINS (6.50 + 30.00) = 783.50
	if got := vbcIBS(t, x); got != "820.00" {
		t.Errorf("vBC IBS/CBS com Omitir = %s, esperava 820.00", got)
	}
	if got := vbcIBS(t, xRef); got != "783.50" {
		t.Errorf("premissa: vBC com CST 01 = %s, esperava 783.50", got)
	}
}

func TestPISCofins_OmitirSimplesENFCe(t *testing.T) {
	e := entradaNFCe()
	e.Itens[0].PISCofins = builder.EntradaPISCofins{Omitir: true}
	x := pisBuild(t, e)
	if strings.Contains(x, "<PIS>") || strings.Contains(x, "<COFINS>") {
		t.Error("NFC-e 65 com Omitir emitiu PIS/COFINS")
	}
	temTodos(t, x, "<vPIS>0.00</vPIS>", "<vCOFINS>0.00</vCOFINS>")

	e = entradaExemplo() // NF-e 55, Simples
	for i := range e.Itens {
		e.Itens[i].PISCofins = builder.EntradaPISCofins{Omitir: true}
	}
	x = pisBuild(t, e)
	if strings.Contains(x, "<PIS>") || strings.Contains(x, "<COFINS>") {
		t.Error("NF-e Simples com Omitir emitiu PIS/COFINS")
	}
}

func TestPISCofins_CST08NaoTributado(t *testing.T) {
	for nome, e := range map[string]builder.EntradaNFe{
		"crt3": pisCRT3(builder.EntradaPISCofins{CST: "08"}),
		"crt1": func() builder.EntradaNFe {
			e := entradaNFCe()
			e.Itens[0].PISCofins = builder.EntradaPISCofins{CST: "08"}
			return e
		}(),
	} {
		t.Run(nome, func(t *testing.T) {
			x := pisBuild(t, e)
			temTodos(t, x, "<PIS><PISNT><CST>08</CST></PISNT></PIS>",
				"<COFINS><COFINSNT><CST>08</CST></COFINSNT></COFINS>",
				"<vPIS>0.00</vPIS>", "<vCOFINS>0.00</vCOFINS>")
		})
	}
}

func TestPISCofins_CST74ZerarBC(t *testing.T) {
	x := pisBuild(t, pisCRT3(builder.EntradaPISCofins{CST: "74", AliqPIS: 0.65, AliqCOFINS: 3, ZerarBC: true}))
	temTodos(t, x,
		"<PIS><PISOutr><CST>74</CST><vBC>0.00</vBC><pPIS>0.00</pPIS><vPIS>0.00</vPIS></PISOutr></PIS>",
		"<COFINS><COFINSOutr><CST>74</CST><vBC>0.00</vBC><pCOFINS>0.00</pCOFINS><vCOFINS>0.00</vCOFINS></COFINSOutr></COFINS>",
		"<vPIS>0.00</vPIS>", "<vCOFINS>0.00</vCOFINS>")
	if got := vbcIBS(t, x); got != "820.00" {
		t.Errorf("vBC IBS/CBS = %s, esperava 820.00", got)
	}
}

// Valor zero da EntradaPISCofins = saída de antes dos campos Omitir/ZerarBC (v1.19.4).
func TestPISCofins_ZeroValueInalterado(t *testing.T) {
	x := pisBuild(t, pisCRT3(builder.EntradaPISCofins{}))
	temTodos(t, x, "<PIS><PISAliq><CST>01</CST><vBC>1000.00</vBC><pPIS>0.65</pPIS><vPIS>6.50</vPIS></PISAliq></PIS>",
		"<COFINS><COFINSAliq><CST>01</CST><vBC>1000.00</vBC><pCOFINS>3.00</pCOFINS><vCOFINS>30.00</vCOFINS></COFINSAliq></COFINS>")
	x = pisBuild(t, entradaNFCe())
	temTodos(t, x, "<PIS><PISNT><CST>07</CST></PISNT></PIS>", "<COFINS><COFINSNT><CST>07</CST></COFINSNT></COFINS>")
}

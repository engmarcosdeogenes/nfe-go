package danfe_test

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/engmarcosdeogenes/nfe-go/builder"
	"github.com/engmarcosdeogenes/nfe-go/danfe"
)

// entradaSimplesRTC imita a prévia que saía em 2 folhas: Simples (CSOSN 102),
// leiaute RTC (dhEmi >= 01/12/2026), sem frete, 1 duplicata e pagamento.
func entradaSimplesRTC(n int, infCpl string) builder.EntradaNFe {
	e := entradaDANFETeste()
	e = emitidaEm(e, depoisRTC)
	e.Frete = builder.EntradaFrete{Modalidade: "9"}
	e.InfCpl = infCpl
	e.Itens = nil
	total := 0.0
	for i := range n {
		e.Itens = append(e.Itens, builder.EntradaItem{
			CProd: fmt.Sprintf("ETQ-%03d", i), CEAN: "SEM GTIN",
			Nome: fmt.Sprintf("Etiquetas para produto %03d", i),
			NCM:  "48211000", CFOP: "5101", Unidade: "UN",
			Quantidade: 30, VUnitario: 2.50,
			ICMS: builder.EntradaICMS{CSOSN: "102"},
		})
		total += 75
	}
	e.Pagamento = []builder.EntradaPagamento{{Forma: "15", Valor: total, APrazo: true}}
	e.Cobranca = &builder.EntradaCobranca{NFat: "42", VOrig: total, Duplicatas: []builder.EntradaDuplicata{
		{NDup: "001", DVenc: time.Date(2027, 1, 12, 0, 0, 0, 0, time.UTC), VDup: total},
	}}
	return e
}

// TestDANFE_PoucosItensUmaFolha: 3 itens cabem na 1ª folha (antes saía 1
// item na 1ª, 1/4 da folha em branco, e os outros 2 + dados adicionais na 2ª).
func TestDANFE_PoucosItensUmaFolha(t *testing.T) {
	pdf, err := danfe.GerarPrevia(assinarEntrada(t, entradaSimplesRTC(3, "Pedido 12493 - Vencimento 12/01/27")), nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := contarPaginas(pdf); got != 1 {
		t.Fatalf("3 itens: %d folhas, esperado 1", got)
	}
	c := decodificarStreamsPDF(t, pdf)
	for _, s := range []string{"ETQ-000", "ETQ-001", "ETQ-002", "DADOS ADICIONAIS", "Pedido 12493", "FRETE POR CONTA"} {
		if !bytes.Contains(c, pdfTexto(s)) {
			t.Errorf("PDF sem %q", s)
		}
	}
	salvarProva(t, "danfe-pag-3-itens.pdf", pdf)
}

// TestDANFE_MuitosItensPaginacao: 40 itens paginam sem perder item; dados
// adicionais e pagamento só uma vez (1ª folha, §3.5) e o cabeçalho em todas.
func TestDANFE_MuitosItensPaginacao(t *testing.T) {
	pdf, err := danfe.Gerar(assinarEntrada(t, entradaSimplesRTC(40, "Pedido 99")), true)
	if err != nil {
		t.Fatal(err)
	}
	paginas := contarPaginas(pdf)
	if paginas < 2 {
		t.Fatalf("40 itens em %d folha", paginas)
	}
	c := decodificarStreamsPDF(t, pdf)
	for _, x := range []struct {
		s    string
		quer int
	}{
		{"NCM 48211000", 40},
		{"DADOS ADICIONAIS", 1},
		{"DADOS DO PAGAMENTO", 1},
		{"CHAVE DE ACESSO", paginas},
		{"CANCELADA", paginas}, // tarja em toda folha
		{"Impresso em", paginas},
	} {
		if got := bytes.Count(c, pdfTexto(x.s)); got != x.quer {
			t.Errorf("%q aparece %d vezes, esperado %d (%d folhas)", x.s, got, x.quer, paginas)
		}
	}
	// Dados adicionais na 1ª folha: vêm antes da 2ª ocorrência do cabeçalho.
	if i, j := bytes.Index(c, pdfTexto("DADOS ADICIONAIS")), nthIndex(c, pdfTexto("CHAVE DE ACESSO"), 2); i < 0 || j < 0 || i > j {
		t.Errorf("dados adicionais fora da 1ª folha (pos %d, 2º cabeçalho %d)", i, j)
	}
	salvarProva(t, "danfe-pag-40-itens.pdf", pdf)
}

// TestDANFE_InfCplLongaContinua: informação complementar maior que o campo
// continua depois dos itens (Anexo II §2.1.8), sem sair da folha.
func TestDANFE_InfCplLongaContinua(t *testing.T) {
	var b strings.Builder
	for i := range 150 {
		fmt.Fprintf(&b, "obs L%03dX texto. ", i)
	}
	pdf, err := danfe.Gerar(assinarEntrada(t, entradaSimplesRTC(3, b.String())), false)
	if err != nil {
		t.Fatal(err)
	}
	c := decodificarStreamsPDF(t, pdf)
	for i := range 150 {
		if s := fmt.Sprintf("L%03dX", i); !bytes.Contains(c, pdfTexto(s)) {
			t.Errorf("PDF sem %q", s)
		}
	}
	if !bytes.Contains(c, []byte(`COMPLEMENTARES \(CONTINUA`)) {
		t.Error("sem bloco de continuação")
	}
	salvarProva(t, "danfe-pag-infcpl-longa.pdf", pdf)
}

func nthIndex(s, sep []byte, n int) int {
	off := 0
	for k := 1; ; k++ {
		i := bytes.Index(s[off:], sep)
		if i < 0 {
			return -1
		}
		if k == n {
			return off + i
		}
		off += i + len(sep)
	}
}

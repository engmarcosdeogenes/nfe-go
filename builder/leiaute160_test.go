package builder_test

import (
	"strings"
	"testing"

	"github.com/engmarcosdeogenes/nfe-go/builder"
)

// NT 2025.002 v1.60 (leiaute em produção desde 14/12/2026): tipo da nota de
// débito/crédito e o bloqueio dos tipos de débito 03 e 08 (B25.1-30, 1289).
func TestLeiaute160_TipoNotaDebitoCredito(t *testing.T) {
	casos := []struct {
		nome, fin, deb, cred, erro string
	}{
		{"normal sem tipo", "1", "", "", ""},
		{"débito 03 bloqueado", "6", "03", "", "B25.1-30"},
		{"débito 08 bloqueado", "6", "08", "", "B25.1-30"},
		{"débito sem tipo", "6", "", "", "exige TpNFDebito"},
		{"débito tipo inválido", "6", "10", "", "inválido"},
		{"crédito sem tipo", "5", "", "", "exige TpNFCredito"},
		{"tipo em nota normal", "1", "01", "", "só valem"},
		{"débito com tipo de crédito", "6", "01", "01", "só vale para nota de crédito"},
	}
	for _, c := range casos {
		t.Run(c.nome, func(t *testing.T) {
			e := entradaExemplo()
			e.FinNFe, e.TpNFDebito, e.TpNFCredito = c.fin, c.deb, c.cred
			_, _, err := builder.Build(e)
			if c.erro == "" {
				if err != nil {
					t.Fatalf("Build: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), c.erro) {
				t.Fatalf("erro = %v, queria conter %q", err, c.erro)
			}
		})
	}
}

// A tag sai logo depois do finNFe, na ordem do XSD (PL_010i).
func TestLeiaute160_TpNFDebitoNoXML(t *testing.T) {
	e := entradaExemplo()
	e.FinNFe, e.TpNFDebito = "6", "04"
	b, _, err := builder.Build(e)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if !strings.Contains(string(b), "<finNFe>6</finNFe><tpNFDebito>04</tpNFDebito><indFinal>") {
		t.Fatalf("tpNFDebito fora do lugar:\n%s", b)
	}
	validarXSD(t, b)
}

// NF-e e NFC-e normais (o que o Notas Fiscais emite) continuam válidas no XSD
// PL_010i v1.02 — o pacote do leiaute 1.60.
func TestLeiaute160_NFeENFCeValidasNoXSD(t *testing.T) {
	for _, mod := range []string{"55", "65"} {
		e := nfSN(mod, "3", "", "", &builder.EntradaIBSCBS{CST: "000", ClassTrib: "000001", AliqIBSUF: 0.1, AliqCBS: 0.9})
		b, _, err := builder.Build(e)
		if err != nil {
			t.Fatalf("mod %s: Build: %v", mod, err)
		}
		validarXSD(t, b)
		if strings.Contains(string(b), "<tpNFDebito>") || strings.Contains(string(b), "<tpNFCredito>") {
			t.Fatalf("mod %s: nota normal não leva tipo de débito/crédito", mod)
		}
	}
}

package builder_test

import (
	"crypto/rand"
	"crypto/rsa"
	"strings"
	"testing"

	"github.com/engmarcosdeogenes/nfe-go/builder"
)

// GO rejeita cStat 878 quando <urlChave> repete a URL do QR Code. UrlChaveNFCe
// separa as duas; vazio mantém o comportamento antigo (urlChave = URL do QR).
func TestNFCe_UrlChaveSeparadaDoQR(t *testing.T) {
	const urlQR = "https://nfeweb.sefaz.go.gov.br/nfeweb/sites/nfce/danfeNFCe"
	const urlChave = "www.sefaz.go.gov.br/nfce/consulta"
	chavePriv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	dig := "K2pTHg8kR8mGZ0lQ2n3sJ4tU5vw="

	for _, tc := range []struct{ nome, urlChave, esperada string }{
		{"separada", urlChave, urlChave},
		{"vazia_usa_url_do_qr", "", urlQR},
	} {
		e := entradaNFCe()
		e.UrlConsultaNFCe = urlQR
		e.UrlChaveNFCe = tc.urlChave
		_, chave, err := builder.Build(e)
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		xmlOnline, _, _ := builder.Build(e)
		off2, err := builder.MontarQRCodeContingenciaNFCe(e, chave, "50.00", dig)
		if err != nil {
			t.Fatal(err)
		}
		off3, err := builder.MontarQRCodeContingenciaNFCeV3(e, chave, "50.00", chavePriv)
		if err != nil {
			t.Fatal(err)
		}
		for caminho, doc := range map[string]string{
			"online":     string(xmlOnline),
			"offline_v2": off2.XMLFragment(),
			"offline_v3": off3.XMLFragment(),
		} {
			t.Run(tc.nome+"/"+caminho, func(t *testing.T) {
				if !strings.Contains(doc, "<urlChave>"+tc.esperada+"</urlChave>") {
					t.Errorf("urlChave esperada %q no XML: %s", tc.esperada, doc)
				}
				if !strings.Contains(doc, "<qrCode>"+urlQR) {
					t.Errorf("qrCode devia começar com %q: %s", urlQR, doc)
				}
				if n := len(tc.esperada); n < 9 || n > 85 {
					t.Errorf("urlChave com %d chars fora de 9..85 (TString do XSD)", n)
				}
			})
		}
	}
}

package cert

import (
	"crypto/x509"
	"encoding/pem"
	"testing"
)

// O AN (www.nfe.fazenda.gov.br) usa Let's Encrypt geração Y e só manda folha + YR2.
// Sem a Root YR no pool a manifestação do destinatário falha no TLS (15/12/2026).
func TestRootCAs_TemISRGRootYRParaOAmbienteNacional(t *testing.T) {
	var achou bool
	resto := icpBrasilRootPEM
	for {
		var b *pem.Block
		b, resto = pem.Decode(resto)
		if b == nil {
			break
		}
		c, err := x509.ParseCertificate(b.Bytes)
		if err != nil {
			t.Fatalf("PEM embutido inválido: %v", err)
		}
		if c.Subject.CommonName == "Root YR" && c.IsCA {
			achou = true
		}
	}
	if !achou {
		t.Fatal("icpbrasil_root.pem sem a ISRG Root YR: TLS com o Ambiente Nacional falha")
	}
}

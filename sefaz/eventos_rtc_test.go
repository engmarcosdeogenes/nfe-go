package sefaz_test

import (
	"context"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/engmarcosdeogenes/nfe-go/sefaz"
)

// sefazRTCFalsa grava URL, SOAPAction e corpo; responde 128/135.
type sefazRTCFalsa struct {
	url, action, enviado string
}

func (s *sefazRTCFalsa) RoundTrip(r *http.Request) (*http.Response, error) {
	b, _ := io.ReadAll(r.Body)
	s.url, s.enviado = r.URL.String(), string(b)
	s.action = r.Header.Get("Content-Type") + " " + r.Header.Get("SOAPAction")
	corpo := `<?xml version="1.0" encoding="UTF-8"?><soap12:Envelope xmlns:soap12="http://www.w3.org/2003/05/soap-envelope"><soap12:Body><nfeResultMsg>` +
		`<retEnvEvento xmlns="http://www.portalfiscal.inf.br/nfe" versao="1.00"><idLote>1</idLote><tpAmb>2</tpAmb><verAplic>T</verAplic>` +
		`<cStat>128</cStat><xMotivo>Lote de Evento Processado</xMotivo><retEvento versao="1.00"><infEvento><tpAmb>2</tpAmb><cStat>135</cStat>` +
		`<xMotivo>Evento registrado e vinculado a NF-e</xMotivo><chNFe>X</chNFe><nProt>891260000000999</nProt></infEvento></retEvento>` +
		`</retEnvEvento></nfeResultMsg></soap12:Body></soap12:Envelope>`
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(corpo)), Header: make(http.Header)}, nil
}

// NT 2026.011: eventos RTC vão para a SVRS (cOrgao 92) mesmo com emitente de GO;
// o 211122 vai para o Ambiente Nacional (cOrgao 91). Body sem embrulho.
func TestEventosRTC_RoteamentoELeiaute(t *testing.T) {
	c := certTeste(t)
	ctx := context.Background()

	f := &sefazRTCFalsa{}
	cl := sefaz.NovoClienteTransporte("52", sefaz.Homologacao, f)
	ret, err := cl.AceitarNotaDebito(ctx, chaveNFe, true, 1, c)
	if err != nil {
		t.Fatal(err)
	}
	if ret.CStatEvento != "135" || len(ret.XMLProcEvento) == 0 {
		t.Errorf("retorno: %+v", ret)
	}
	if !strings.Contains(f.url, "svrs.rs.gov.br") {
		t.Errorf("211134 foi para %s, queria SVRS", f.url)
	}
	contem(t, f.enviado,
		`<soap12:Body><nfeDadosMsg xmlns="http://www.portalfiscal.inf.br/nfe/wsdl/NFeRecepcaoEvento4">`,
		`<infEvento Id="ID211134`+chaveNFe+`01">`, `<cOrgao>92</cOrgao>`, `<CNPJ>`+c.CNPJ()+`</CNPJ>`,
		`<detEvento versao="1.00"><descEvento>Aceite de crédito na apuração por emissão de nota de débito</descEvento><cOrgaoAutor>52</cOrgaoAutor><tpAutor>2</tpAutor><verAplic>nfe-go</verAplic><indAceitacao>1</indAceitacao></detEvento>`)

	f = &sefazRTCFalsa{}
	cl = sefaz.NovoClienteTransporte("52", sefaz.Homologacao, f)
	if _, err := cl.SolicitarCreditoCBSDevolucao(ctx, chaveNFe, sefaz.AutorEmitente, []sefaz.ItemCreditoCBS{{NItem: 1, VCredCBS: 9.25}, {NItem: 3, VCredCBS: 1}}, 1, c); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(f.url, "hom1.nfe.fazenda.gov.br") || !strings.Contains(f.action, "nfeRecepcaoEventoNF") {
		t.Errorf("211122 foi para %s (%s), queria o AN", f.url, f.action)
	}
	contem(t, f.enviado, `<cOrgao>91</cOrgao>`, `<CNPJ>34152609000106</CNPJ>`, `<tpEvento>211122</tpEvento>`,
		`<gCreditoCBS nItem="1"><vCredCBS>9.25</vCredCBS></gCreditoCBS><gCreditoCBS nItem="3"><vCredCBS>1.00</vCredCBS></gCreditoCBS>`)

	f = &sefazRTCFalsa{}
	cl = sefaz.NovoClienteTransporte("52", sefaz.Homologacao, f)
	if _, err := cl.CancelarEventoRTC(ctx, chaveNFe, sefaz.AutorEmitente, "211122", "891260000000999", 1, c); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(f.url, "hom1.nfe.fazenda.gov.br") {
		t.Errorf("cancelamento do 211122 foi para %s, queria o AN", f.url)
	}
	contem(t, f.enviado, `<infEvento Id="ID110001`+chaveNFe+`01">`, `<tpEventoAut>211122</tpEventoAut><nProtEvento>891260000000999</nProtEvento>`)
}

func TestEventosRTC_Recusas(t *testing.T) {
	c := certTeste(t)
	cl := sefaz.NovoClienteTransporte("52", sefaz.Homologacao, &sefazRTCFalsa{})
	ctx := context.Background()
	if _, err := cl.AceitarNotaDebito(ctx, chaveNFCe, true, 1, c); err == nil {
		t.Error("NFC-e: esperava erro (P12-10)")
	}
	if _, err := cl.SolicitarCreditoCBSDevolucao(ctx, chaveNFe, 1, []sefaz.ItemCreditoCBS{{1, 1}, {1, 2}}, 1, c); err == nil {
		t.Error("nItem repetido: esperava erro")
	}
	if _, err := cl.SolicitarCreditoCBSDevolucao(ctx, chaveNFe, 3, []sefaz.ItemCreditoCBS{{1, 1}}, 1, c); err == nil {
		t.Error("tpAutor 3: esperava erro")
	}
	if _, err := cl.CancelarEventoRTC(ctx, chaveNFe, 2, "211134", "891260000000999", 1, c); err == nil {
		t.Error("211134 não é cancelável: esperava erro")
	}
}

// O detEvento confere com o XSD oficial (PL_010i v1.02, pasta Evento).
func TestEventosRTC_XSD(t *testing.T) {
	py := pythonLxml(t)
	d211122, err := sefaz.DetCreditoCBSDevolucao("52", 1, []sefaz.ItemCreditoCBS{{NItem: 1, VCredCBS: 9.25}, {NItem: 2, VCredCBS: 0.01}})
	if err != nil {
		t.Fatal(err)
	}
	d211134, _ := sefaz.DetAceiteNotaDebito("52", false)
	d110001, err := sefaz.DetCancelamentoEvento("52", "211122", "891260000000999")
	if err != nil {
		t.Fatal(err)
	}
	const script = `
import sys
from lxml import etree
sch = etree.XMLSchema(etree.parse(sys.argv[1]))
doc = etree.parse(sys.argv[2])
sch.validate(doc)
for e in sch.error_log:
    print(e.line, e.message)
`
	dir := filepath.Join("..", "testdata", "schemas", "nfe", "rtc")
	for xsd, det := range map[string]string{"e211122_v1.00.xsd": d211122, "e211134_v1.00.xsd": d211134, "e110001_v1.00.xsd": d110001} {
		doc := strings.Replace(det, `<detEvento versao="1.00">`, `<detEvento xmlns="http://www.portalfiscal.inf.br/nfe" versao="1.00">`, 1)
		arq := filepath.Join(t.TempDir(), "det.xml")
		if err := os.WriteFile(arq, []byte(`<?xml version="1.0" encoding="UTF-8"?>`+doc), 0o600); err != nil {
			t.Fatal(err)
		}
		out, err := exec.Command(py, "-c", script, filepath.Join(dir, xsd), arq).CombinedOutput()
		if err != nil || strings.TrimSpace(string(out)) != "" {
			t.Errorf("%s: %v %s", xsd, err, out)
		}
	}
}

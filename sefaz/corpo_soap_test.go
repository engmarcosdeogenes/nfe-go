package sefaz_test

import (
	"context"
	"io"
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/engmarcosdeogenes/nfe-go/sefaz"
)

// gravaCorpo guarda o envelope de cada chamada e responde um envelope vazio
// (o parse da resposta pode falhar; aqui só interessa o que foi enviado).
type gravaCorpo struct{ corpos []string }

func (g *gravaCorpo) RoundTrip(r *http.Request) (*http.Response, error) {
	b, _ := io.ReadAll(r.Body)
	g.corpos = append(g.corpos, string(b))
	resp := `<?xml version="1.0" encoding="UTF-8"?>` +
		`<soap12:Envelope xmlns:soap12="http://www.w3.org/2003/05/soap-envelope"><soap12:Body/></soap12:Envelope>`
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(resp)), Header: make(http.Header)}, nil
}

var reFilhoBody = regexp.MustCompile(`<soap12:Body>(<[^>]+>)(<[^>]+>)?`)

// chamadasSOAP dispara cada serviço que monta o body com corpoSOAP.
func chamadasSOAP(t *testing.T, cuf string) map[string]string {
	t.Helper()
	c := certTeste(t)
	ctx := context.Background()
	chave := cuf + "261167145427000159550010000000011325235927"
	nfe := []byte(`<NFe xmlns="http://www.portalfiscal.inf.br/nfe"><infNFe Id="NFe1"></infNFe></NFe>`)
	just := "justificativa de teste com mais de quinze"
	casos := []struct {
		nome string
		f    func(cl *sefaz.Cliente)
	}{
		{"nfeAutorizacaoLote", func(cl *sefaz.Cliente) { _, _ = cl.EnviarLote(ctx, sefaz.LoteNFe{IDLote: "1", NFes: [][]byte{nfe}}) }},
		{"nfeRetAutorizacaoLote", func(cl *sefaz.Cliente) { _, _ = cl.ConsultarLote(ctx, "123456789012345") }},
		{"nfeConsultaNF", func(cl *sefaz.Cliente) { _, _ = cl.ConsultarProtocolo(ctx, chave) }},
		{"nfeStatusServicoNF", func(cl *sefaz.Cliente) { _, _ = cl.StatusServico(ctx) }},
		{"nfeRecepcaoEvento/cancelamento", func(cl *sefaz.Cliente) { _, _ = cl.Cancelar(ctx, chave, "123456789012345", just, c) }},
		{"nfeRecepcaoEvento/cce", func(cl *sefaz.Cliente) {
			_, _ = cl.CartaCorrecao(ctx, c, chave, "correcao de teste com texto suficiente", "", 1)
		}},
		{"nfeRecepcaoEvento/substituicao", func(cl *sefaz.Cliente) {
			nfce := chave[:20] + "65" + chave[22:]
			_, _ = cl.CancelarPorSubstituicao(ctx, nfce, "123456789012345", just, nfce[:43]+"8", c)
		}},
		{"nfeRecepcaoEvento/ator", func(cl *sefaz.Cliente) { _, _ = cl.AtorInteressado(ctx, chave, "11222333000181", "", false, 1, c) }},
		{"nfeInutilizacaoNF", func(cl *sefaz.Cliente) { _, _ = cl.Inutilizar(ctx, "11222333000181", "55", "1", "10", "12", just, c) }},
	}
	out := map[string]string{}
	for _, cs := range casos {
		g := &gravaCorpo{}
		cs.f(sefaz.NovoClienteTransporte(cuf, sefaz.Producao, g))
		if len(g.corpos) != 1 {
			t.Fatalf("%s cUF %s: esperava 1 chamada SOAP, houve %d", cs.nome, cuf, len(g.corpos))
		}
		out[cs.nome] = g.corpos[0]
	}
	return out
}

// PE (e as demais SEFAZ fora de GO) recusam o elemento da operação em volta
// do nfeDadosMsg: cStat 587 "Namespace difere do padrão da NF-e" no
// NFeStatusServico4 de produção de PE em 05/12/2026; sem ele, 107.
func TestCorpoSOAP_PE_NfeDadosMsgDiretoNoBody(t *testing.T) {
	for nome, corpo := range chamadasSOAP(t, "26") {
		m := reFilhoBody.FindStringSubmatch(corpo)
		if m == nil || !strings.HasPrefix(m[1], `<nfeDadosMsg xmlns="http://www.portalfiscal.inf.br/nfe/wsdl/`) {
			t.Errorf("%s: o filho do soap12:Body deveria ser <nfeDadosMsg xmlns=wsdl>, veio %q", nome, m)
			continue
		}
		op := strings.SplitN(nome, "/", 2)[0]
		if strings.Contains(corpo, "<"+op+" ") || strings.Contains(corpo, "</"+op+">") {
			t.Errorf("%s: PE não pode levar o elemento <%s>", nome, op)
		}
	}
}

// GO continua byte a byte como antes (500+ NF-e autorizadas nesse formato).
func TestCorpoSOAP_GO_MantemOperacaoEmbrulhada(t *testing.T) {
	for nome, corpo := range chamadasSOAP(t, "52") {
		op := strings.SplitN(nome, "/", 2)[0]
		m := reFilhoBody.FindStringSubmatch(corpo)
		if m == nil || !strings.HasPrefix(m[1], "<"+op+` xmlns="http://www.portalfiscal.inf.br/nfe/wsdl/`) || m[2] != "<nfeDadosMsg>" {
			t.Errorf("%s: GO deveria seguir <%s xmlns=wsdl><nfeDadosMsg>, veio %q", nome, op, m)
		}
		if !strings.Contains(corpo, "</nfeDadosMsg></"+op+"></soap12:Body>") {
			t.Errorf("%s: fechamento do embrulho de GO mudou", nome)
		}
	}
}

func TestCorpoSOAP_GO_StatusIgualAoAntigo(t *testing.T) {
	g := &gravaCorpo{}
	_, _ = sefaz.NovoClienteTransporte("52", sefaz.Producao, g).StatusServico(context.Background())
	antigo := `<soap12:Body><nfeStatusServicoNF xmlns="http://www.portalfiscal.inf.br/nfe/wsdl/NFeStatusServico4">` +
		`<nfeDadosMsg><consStatServ versao="4.00" xmlns="http://www.portalfiscal.inf.br/nfe">` +
		`<tpAmb>1</tpAmb><cUF>52</cUF><xServ>STATUS</xServ></consStatServ></nfeDadosMsg>` +
		`</nfeStatusServicoNF></soap12:Body>`
	if len(g.corpos) != 1 || !strings.Contains(g.corpos[0], antigo) {
		t.Fatalf("body do status de GO mudou:\n%v", g.corpos)
	}
}

func TestCorpoSOAP_PE_StatusComoAprovadoNaSEFAZ(t *testing.T) {
	g := &gravaCorpo{}
	_, _ = sefaz.NovoClienteTransporte("26", sefaz.Producao, g).StatusServico(context.Background())
	esperado := `<soap12:Body><nfeDadosMsg xmlns="http://www.portalfiscal.inf.br/nfe/wsdl/NFeStatusServico4">` +
		`<consStatServ versao="4.00" xmlns="http://www.portalfiscal.inf.br/nfe">` +
		`<tpAmb>1</tpAmb><cUF>26</cUF><xServ>STATUS</xServ></consStatServ></nfeDadosMsg></soap12:Body>`
	if len(g.corpos) != 1 || !strings.Contains(g.corpos[0], esperado) {
		t.Fatalf("body do status de PE:\n%v", g.corpos)
	}
}

// Manifestação do destinatário (cOrgao 91) vai ao Ambiente Nacional em
// qualquer UF, com o envelope do AN (nfeDadosMsg direto, action
// nfeRecepcaoEventoNF). Mandada à SEFAZ-GO o lote era rejeitado e nenhuma
// manifestação ficava registrada (15/12/2026).
func TestManifestar_VaiAoAmbienteNacional(t *testing.T) {
	c := certTeste(t)
	ambs := []struct {
		a   sefaz.Ambiente
		url string
	}{
		{sefaz.Producao, "https://www.nfe.fazenda.gov.br/NFeRecepcaoEvento4/NFeRecepcaoEvento4.asmx"},
		{sefaz.Homologacao, "https://hom1.nfe.fazenda.gov.br/NFeRecepcaoEvento4/NFeRecepcaoEvento4.asmx"},
	}
	for _, cuf := range []string{"52", "26", "35"} {
		for _, amb := range ambs {
			f := &sefazRTCFalsa{}
			cl := sefaz.NovoClienteTransporte(cuf, amb.a, f)
			chave := cuf + "261167145427000159550010000000011325235927"
			ret, err := cl.Manifestar(context.Background(), "11222333000181", chave, "nao_realizada", "Mercadoria divergente do pedido, devolvida", c)
			if err != nil {
				t.Fatalf("cUF %s: %v", cuf, err)
			}
			if f.url != amb.url {
				t.Errorf("cUF %s: manifestação foi para %s, queria %s", cuf, f.url, amb.url)
			}
			if !strings.Contains(f.action, `action="http://www.portalfiscal.inf.br/nfe/wsdl/NFeRecepcaoEvento4/nfeRecepcaoEventoNF"`) {
				t.Errorf("cUF %s: SOAPAction %q, queria nfeRecepcaoEventoNF", cuf, f.action)
			}
			contem(t, f.enviado,
				`<soap12:Body><nfeDadosMsg xmlns="http://www.portalfiscal.inf.br/nfe/wsdl/NFeRecepcaoEvento4"><envEvento versao="1.00" xmlns="http://www.portalfiscal.inf.br/nfe">`,
				`<cOrgao>91</cOrgao>`, `<tpEvento>210240</tpEvento>`, `<xJust>Mercadoria divergente do pedido, devolvida</xJust>`,
				`</envEvento></nfeDadosMsg></soap12:Body>`)
			if strings.Contains(f.enviado, "<nfeRecepcaoEvento ") {
				t.Errorf("cUF %s: o AN não aceita o elemento da operação em volta do nfeDadosMsg", cuf)
			}
			if ret.CStat != "128" || ret.CStatEvento != "135" || ret.NProt != "891260000000999" {
				t.Errorf("cUF %s: retorno %+v", cuf, ret)
			}
		}
	}
}

// 493 em produção (15/12/2026): descEvento com acento não passa no XSD do AN.
func TestManifestar_DescEventoSemAcentoComoNoXSD(t *testing.T) {
	c := certTeste(t)
	for tipo, desc := range map[string]string{
		"ciencia": "Ciencia da Operacao", "confirmacao": "Confirmacao da Operacao",
		"desconhecimento": "Desconhecimento da Operacao", "nao_realizada": "Operacao nao Realizada",
	} {
		f := &sefazRTCFalsa{}
		cl := sefaz.NovoClienteTransporte("52", sefaz.Producao, f)
		if _, err := cl.Manifestar(context.Background(), "11222333000181", "52261167145427000159550010000000011325235927", tipo, "Mercadoria divergente do pedido, devolvida", c); err != nil {
			t.Fatalf("%s: %v", tipo, err)
		}
		contem(t, f.enviado, "<descEvento>"+desc+"</descEvento>")
	}
}

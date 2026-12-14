package sefaz

import (
	"bytes"
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/engmarcosdeogenes/nfe-go/cert"
)

// soapAction mapeia cada serviço para o HTTP SOAPAction header exigido pela SEFAZ.
var soapAction = map[Servico]string{
	ServicoAutorizacao:        "http://www.portalfiscal.inf.br/nfe/wsdl/NFeAutorizacao4/nfeAutorizacaoLote",
	ServicoRetAutorizacao:     "http://www.portalfiscal.inf.br/nfe/wsdl/NFeRetAutorizacao4/nfeRetAutorizacaoLote",
	ServicoConsultaProtocolo:  "http://www.portalfiscal.inf.br/nfe/wsdl/NFeConsultaProtocolo4/nfeConsultaNF",
	ServicoRecepcaoEvento:     "http://www.portalfiscal.inf.br/nfe/wsdl/NFeRecepcaoEvento4/nfeRecepcaoEvento",
	ServicoInutilizacao:       "http://www.portalfiscal.inf.br/nfe/wsdl/NFeInutilizacao4/nfeInutilizacaoNF",
	ServicoStatusServico:      "http://www.portalfiscal.inf.br/nfe/wsdl/NFeStatusServico4/nfeStatusServicoNF",
	ServicoDistribuicaoDFe:    "http://www.portalfiscal.inf.br/nfe/wsdl/NFeDistribuicaoDFe/nfeDistDFeInteresse",
	ServicoConsultaCadastro:   "http://www.portalfiscal.inf.br/nfe/wsdl/CadConsultaCadastro4/consultaCadastro",
	ServicoRecepcaoEventoAN:   "http://www.portalfiscal.inf.br/nfe/wsdl/NFeRecepcaoEvento4/nfeRecepcaoEventoNF",
	ServicoRecepcaoEventoSVRS: "http://www.portalfiscal.inf.br/nfe/wsdl/NFeRecepcaoEvento4/nfeRecepcaoEvento",
}

// Cliente é o cliente SOAP para os webservices SEFAZ.
// Inicializar via NovoCliente.
type Cliente struct {
	cuf  string
	amb  Ambiente
	http *http.Client
	// embrulhar: põe o elemento da operação (ex.: <nfeAutorizacaoLote>) em
	// volta do <nfeDadosMsg>. Ver corpoSOAP.
	embrulhar bool
}

// ufsComOperacaoEmbrulhada lista as UFs cujo autorizador recebe o body SOAP
// no formato antigo deste pacote: <operacao xmlns=wsdl><nfeDadosMsg>….
// O WSDL 4.00 é document/literal NÃO empacotado — o filho do soap12:Body é
// o próprio <nfeDadosMsg xmlns=wsdl> — e é isso que as outras SEFAZ exigem.
// Conferido em 05/12/2026 no NFeStatusServico4 de produção, mesmo certificado,
// os dois formatos: PE, MT -> embrulhado dá cStat 587 "Namespace difere do
// padrão"; SVRS, SVAN, SP -> 242 "Mensagem SOAP inválida"; BA -> 404; MG ->
// SOAP Fault (sem método de despacho). Sem embrulho todos deram 107. GO aceita
// os dois (107/107); fica no formato antigo só porque é o que tem 500+ NF-e
// autorizadas e não dá para provar autorização/evento sem emitir nota.
var ufsComOperacaoEmbrulhada = map[string]bool{"52": true}

// corpoSOAP monta o filho do soap12:Body: <nfeDadosMsg xmlns=nsWSDL>dados
// </nfeDadosMsg>, ou, para as UFs de ufsComOperacaoEmbrulhada,
// <operacao xmlns=nsWSDL><nfeDadosMsg>dados</nfeDadosMsg></operacao>.
func (cl *Cliente) corpoSOAP(nsWSDL, operacao, dados string) string {
	if cl.embrulhar {
		return `<` + operacao + ` xmlns="` + nsWSDL + `">` +
			`<nfeDadosMsg>` + dados + `</nfeDadosMsg>` +
			`</` + operacao + `>`
	}
	return `<nfeDadosMsg xmlns="` + nsWSDL + `">` + dados + `</nfeDadosMsg>`
}

// NovoCliente cria um Cliente autenticado com o certificado A1 fornecido.
// cuf: código IBGE da UF emitente (2 dígitos, ex: "52" para GO).
func NovoCliente(cuf string, amb Ambiente, c *cert.Certificado) (*Cliente, error) {
	// cuf vazio é o que sobra de um builder.EstadoCodigo[uf] que não achou a
	// UF. Sem esse guarda ObterURL não acha a tabela do estado e cai no SVRS
	// calado — a nota vai pro autorizador errado. Falhar aqui é o único jeito
	// de o chamador descobrir que a UF da empresa está inválida.
	if !ehCodigoUF(cuf) {
		return nil, fmt.Errorf("sefaz: cUF inválido: %q (esperado o código IBGE de 2 dígitos da UF do emitente)", cuf)
	}
	tlsCfg := c.TLSConfig()
	transport := &http.Transport{
		TLSClientConfig: tlsCfg,
	}
	httpClient := &http.Client{
		Transport: transport,
		Timeout:   30 * time.Second,
	}
	return &Cliente{cuf: cuf, amb: amb, http: httpClient, embrulhar: ufsComOperacaoEmbrulhada[cuf]}, nil
}

// NovoClienteTransporte cria um Cliente com transport HTTP customizado.
// Destinado a testes — permite injetar um http.RoundTripper mock sem certificado real.
func NovoClienteTransporte(cuf string, amb Ambiente, rt http.RoundTripper) *Cliente {
	return &Cliente{
		cuf:       cuf,
		amb:       amb,
		http:      &http.Client{Transport: rt, Timeout: 30 * time.Second},
		embrulhar: ufsComOperacaoEmbrulhada[cuf],
	}
}

// ehCodigoUF confere que cuf são 2 dígitos. Não valida contra a lista de UFs
// de propósito: o serviço de distribuição DFe é nacional e usa "91", que não é
// UF nenhuma. O que precisa ser barrado é o vazio/lixo.
func ehCodigoUF(cuf string) bool {
	if len(cuf) != 2 {
		return false
	}
	for _, c := range cuf {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

// ── Envelope SOAP ─────────────────────────────────────────────────────────────

const soapEnvelopeTPL = `<?xml version="1.0" encoding="UTF-8"?>` +
	`<soap12:Envelope xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance" ` +
	`xmlns:xsd="http://www.w3.org/2001/XMLSchema" ` +
	`xmlns:soap12="http://www.w3.org/2003/05/soap-envelope">` +
	`<soap12:Body>%s</soap12:Body>` +
	`</soap12:Envelope>`

func envelopar(body string) []byte {
	return []byte(fmt.Sprintf(soapEnvelopeTPL, body))
}

// removerDeclaracaoXML retira o prólogo `<?xml ...?>` de um XML já assinado,
// se presente. Necessário antes de embutir esse XML dentro de outro documento
// XML/SOAP — um documento não pode conter uma segunda declaração no meio dele.
func removerDeclaracaoXML(x []byte) []byte {
	t := bytes.TrimSpace(x)
	if bytes.HasPrefix(t, []byte("<?xml")) {
		if i := bytes.Index(t, []byte("?>")); i >= 0 {
			return bytes.TrimSpace(t[i+2:])
		}
	}
	return t
}

// ── Chamada genérica ──────────────────────────────────────────────────────────

// chamar envia um envelope SOAP para o serviço indicado e retorna o body da resposta.
func (cl *Cliente) chamar(ctx context.Context, srv Servico, soapBody string) ([]byte, error) {
	url := ObterURL(cl.cuf, srv, cl.amb)
	if url == "" {
		return nil, fmt.Errorf("sefaz: URL não encontrada para cuf=%s srv=%s amb=%s", cl.cuf, srv, cl.amb)
	}

	payload := envelopar(soapBody)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(payload))
	if err != nil {
		return nil, fmt.Errorf("sefaz: criar request: %w", err)
	}
	contentType := "application/soap+xml; charset=utf-8"
	if action, ok := soapAction[srv]; ok {
		// SOAP 1.2 carrega a action como parâmetro do Content-Type, não no
		// header SOAPAction (isso é convenção SOAP 1.1). Alguns dispatchers
		// WCF/.NET (caso da SEFAZ-GO) dependem disso pra rotear pra operação
		// certa; sem o parâmetro, cai num erro genérico não tratado no
		// servidor (cStat=999 "Erro não catalogado"). Mantemos o header
		// SOAPAction também, de graça, pra compatibilidade com servidores
		// que ainda esperam o padrão SOAP 1.1.
		contentType += `; action="` + action + `"`
		req.Header.Set("SOAPAction", action)
	}
	req.Header.Set("Content-Type", contentType)

	resp, err := cl.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("sefaz: HTTP %s: %w", srv, err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("sefaz: ler resposta: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("sefaz: HTTP %d de %s: %s", resp.StatusCode, url, truncar(body, 512))
	}

	return body, nil
}

// ── Tipos de resposta compartilhados ─────────────────────────────────────────

// RetornoSEFAZ contém o cStat e xMotivo presentes em qualquer retorno SEFAZ.
type RetornoSEFAZ struct {
	CStat    string `xml:"cStat"`
	XMotivo  string `xml:"xMotivo"`
	Ambiente string `xml:"tpAmb"`
}

// extrairEnvelope extrai o conteúdo do primeiro <return> dentro do SOAP Body.
func extrairEnvelope(soapResp []byte) ([]byte, error) {
	type soapBody struct {
		InnerXML []byte `xml:",innerxml"`
	}
	type envelope struct {
		Body soapBody `xml:"Body"`
	}
	var env envelope
	if err := xml.Unmarshal(soapResp, &env); err != nil {
		return nil, fmt.Errorf("sefaz: parse envelope: %w (resposta: %s)", err, truncar(soapResp, 256))
	}
	// O conteúdo está dentro de <nfeXxxResult> ou similar; retornamos o innerXML do Body
	// para que cada função de serviço faça seu próprio unmarshal.
	return env.Body.InnerXML, nil
}

func truncar(b []byte, n int) string {
	if len(b) > n {
		return string(b[:n]) + "…"
	}
	return string(b)
}

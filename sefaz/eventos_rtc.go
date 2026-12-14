package sefaz

import (
	"context"
	"encoding/xml"
	"fmt"
	"strings"
	"time"

	"github.com/engmarcosdeogenes/nfe-go/cert"
	"github.com/engmarcosdeogenes/nfe-go/sign"
)

// ── Eventos da Reforma Tributária (NT 2026.011 v1.00, "Eventos RTC") ─────────
//
// 1º grupo da NT (teste 11/01/2027, produção 18/01/2027) que cabe a um emissor de
// mercadoria: 211122 (crédito de CBS na devolução de venda anterior a 2027) e
// 211134 (aceite de crédito por nota de débito). Os outros dois do 1º grupo
// (412150/412154, desembaraço em área incentivada) têm o Fisco como autor — o
// contribuinte só os recebe pela distribuição DF-e.
//
// Diferenças em relação aos eventos de sempre (cancelamento, CC-e):
//   - não vão para o autorizador da UF: os eventos RTC são autorizados na SVRS
//     (cOrgao=92, para qualquer UF), e o 211122 no Ambiente Nacional (cOrgao=91);
//   - a NT pede um evento por lote (§2.2) — é o que este pacote sempre faz;
//   - descEvento tem acento (é enumeração do XSD: tem que ir exatamente assim);
//   - body SOAP não empacotado (SVRS e AN rejeitam o embrulho, ver client.go).
//
// O cancelamento desses eventos é o 110001 genérico (CancelarEventoRTC).

const (
	TpEventoCreditoCBSDevolucao = "211122"
	TpEventoAceiteNotaDebito    = "211134"
	TpEventoCancelamentoEvento  = "110001"

	descCreditoCBSDevolucao = "Solicitação de Apropriação de Crédito de CBS relativo a bens recebidos em devolução de vendas anteriores a janeiro/2027"
	descAceiteNotaDebito    = "Aceite de crédito na apuração por emissão de nota de débito"
	descCancelamentoEvento  = "Cancelamento de Evento"

	cOrgaoSVRS = "92"
	cOrgaoAN   = "91"
)

// Autor do evento RTC (tpAutor). O CNPJ do <infEvento> sai daqui: emitente = o
// da chave; destinatário = o do certificado.
const (
	AutorEmitente     = 1
	AutorDestinatario = 2
)

// EventosRTCCancelaveis são os tpEvento aceitos em tpEventoAut do 110001
// (enumeração do e110001_v1.00.xsd, PL_010i v1.02).
var EventosRTCCancelaveis = map[string]bool{
	"112120": true, "112124": true, "112130": true, "112140": true, "112160": true,
	"211122": true, "211124": true, "211130": true, "211158": true, "211170": true,
	"211190": true, "412150": true, "412154": true,
}

// ItemCreditoCBS é um gCreditoCBS do 211122: nItem da nota e o valor do crédito
// de CBS (= PIS + COFINS que incidiram na venda original daquele item).
type ItemCreditoCBS struct {
	NItem    int
	VCredCBS float64
}

// DetCreditoCBSDevolucao monta o <detEvento> do 211122. Exportado para o
// chamador poder conferir/arquivar o XML antes de enviar.
func DetCreditoCBSDevolucao(cufAutor string, tpAutor int, itens []ItemCreditoCBS) (string, error) {
	if tpAutor != AutorEmitente && tpAutor != AutorDestinatario {
		return "", fmt.Errorf("sefaz: 211122: tpAutor deve ser 1 (emitente) ou 2 (destinatário)")
	}
	if !ehCodigoUF(cufAutor) {
		return "", fmt.Errorf("sefaz: 211122: cOrgaoAutor inválido: %q", cufAutor)
	}
	if len(itens) == 0 || len(itens) > 990 {
		return "", fmt.Errorf("sefaz: 211122: informe de 1 a 990 itens (tem %d)", len(itens))
	}
	var b strings.Builder
	b.WriteString(`<detEvento versao="1.00">`)
	b.WriteString(`<descEvento>` + descCreditoCBSDevolucao + `</descEvento>`)
	b.WriteString(`<cOrgaoAutor>` + cufAutor + `</cOrgaoAutor>`)
	fmt.Fprintf(&b, `<tpAutor>%d</tpAutor>`, tpAutor)
	b.WriteString(`<verAplic>` + verAplicEvento + `</verAplic>`)
	vistos := map[int]bool{}
	for _, it := range itens {
		if it.NItem < 1 || it.NItem > 990 {
			return "", fmt.Errorf("sefaz: 211122: nItem fora de 1-990: %d", it.NItem)
		}
		if vistos[it.NItem] {
			return "", fmt.Errorf("sefaz: 211122: nItem %d repetido (rejeição 215, P24-05)", it.NItem)
		}
		vistos[it.NItem] = true
		if it.VCredCBS <= 0 {
			return "", fmt.Errorf("sefaz: 211122: vCredCBS do item %d deve ser maior que zero", it.NItem)
		}
		fmt.Fprintf(&b, `<gCreditoCBS nItem="%d"><vCredCBS>%.2f</vCredCBS></gCreditoCBS>`, it.NItem, it.VCredCBS)
	}
	b.WriteString(`</detEvento>`)
	return b.String(), nil
}

// DetAceiteNotaDebito monta o <detEvento> do 211134 (autor sempre o destinatário).
func DetAceiteNotaDebito(cufAutor string, aceita bool) (string, error) {
	if !ehCodigoUF(cufAutor) {
		return "", fmt.Errorf("sefaz: 211134: cOrgaoAutor inválido: %q", cufAutor)
	}
	ind := "0"
	if aceita {
		ind = "1"
	}
	return `<detEvento versao="1.00">` +
		`<descEvento>` + descAceiteNotaDebito + `</descEvento>` +
		`<cOrgaoAutor>` + cufAutor + `</cOrgaoAutor>` +
		`<tpAutor>2</tpAutor>` +
		`<verAplic>` + verAplicEvento + `</verAplic>` +
		`<indAceitacao>` + ind + `</indAceitacao>` +
		`</detEvento>`, nil
}

// DetCancelamentoEvento monta o <detEvento> do 110001.
func DetCancelamentoEvento(cufAutor, tpEventoAut, nProtEvento string) (string, error) {
	if !ehCodigoUF(cufAutor) {
		return "", fmt.Errorf("sefaz: 110001: cOrgaoAutor inválido: %q", cufAutor)
	}
	if !EventosRTCCancelaveis[tpEventoAut] {
		return "", fmt.Errorf("sefaz: 110001: evento %s não admite cancelamento (P23-10)", tpEventoAut)
	}
	if n := len(nProtEvento); n != 15 && n != 17 {
		return "", fmt.Errorf("sefaz: 110001: nProtEvento deve ter 15 ou 17 dígitos (tem %d)", n)
	}
	return `<detEvento versao="1.00">` +
		`<descEvento>` + descCancelamentoEvento + `</descEvento>` +
		`<cOrgaoAutor>` + cufAutor + `</cOrgaoAutor>` +
		`<verAplic>` + verAplicEvento + `</verAplic>` +
		`<tpEventoAut>` + tpEventoAut + `</tpEventoAut>` +
		`<nProtEvento>` + escaparXML(nProtEvento) + `</nProtEvento>` +
		`</detEvento>`, nil
}

// SolicitarCreditoCBSDevolucao registra o 211122 (NT 2026.011 §2.13) no Ambiente
// Nacional. Nota de devolução (finNFe=4) ou de crédito/débito por recusa, que
// referencia venda de antes de 2027. Autor: emitente se a nota é de entrada
// (tpNF=0), destinatário se é de saída (tpNF=1) — a SEFAZ confere (1347).
// cOrgaoAutor = UF do Cliente. nSeq: 1, ou o próximo depois de um 110001.
func (cl *Cliente) SolicitarCreditoCBSDevolucao(ctx context.Context, chave string, tpAutor int, itens []ItemCreditoCBS, nSeq int, c *cert.Certificado) (*RetornoEvento, error) {
	if err := conferirChaveNFe55(chave); err != nil {
		return nil, err
	}
	det, err := DetCreditoCBSDevolucao(cl.cuf, tpAutor, itens)
	if err != nil {
		return nil, err
	}
	return cl.enviarEventoEm(ctx, c, ServicoRecepcaoEventoAN, cOrgaoAN, cnpjAutorRTC(chave, tpAutor, c), chave, TpEventoCreditoCBSDevolucao, nSeq, det)
}

// AceitarNotaDebito registra o 211134 (NT 2026.011 §2.17) na SVRS: o fornecedor
// (destinatário da nota de débito tipo 09, emitida pelo adquirente) aceita ou
// não o crédito na apuração. Evento substitutivo (nSeq cresce a cada envio),
// sem cancelamento.
func (cl *Cliente) AceitarNotaDebito(ctx context.Context, chave string, aceita bool, nSeq int, c *cert.Certificado) (*RetornoEvento, error) {
	if err := conferirChaveNFe55(chave); err != nil {
		return nil, err
	}
	det, err := DetAceiteNotaDebito(cl.cuf, aceita)
	if err != nil {
		return nil, err
	}
	return cl.enviarEventoEm(ctx, c, ServicoRecepcaoEventoSVRS, cOrgaoSVRS, cnpjAutorRTC(chave, AutorDestinatario, c), chave, TpEventoAceiteNotaDebito, nSeq, det)
}

// CancelarEventoRTC registra o 110001 (NT 2026.011 §2.32). nSeqEvento é o do
// evento cancelado (entra no Id); tpAutor tem que ser o do evento original (1113).
// O 211122 é cancelado no AN; os demais na SVRS (1355/1356).
func (cl *Cliente) CancelarEventoRTC(ctx context.Context, chave string, tpAutor int, tpEventoAut, nProtEvento string, nSeqEvento int, c *cert.Certificado) (*RetornoEvento, error) {
	if err := conferirChaveNFe55(chave); err != nil {
		return nil, err
	}
	det, err := DetCancelamentoEvento(cl.cuf, tpEventoAut, nProtEvento)
	if err != nil {
		return nil, err
	}
	srv, orgao := ServicoRecepcaoEventoSVRS, cOrgaoSVRS
	if tpEventoAut == TpEventoCreditoCBSDevolucao {
		srv, orgao = ServicoRecepcaoEventoAN, cOrgaoAN
	}
	return cl.enviarEventoEm(ctx, c, srv, orgao, cnpjAutorRTC(chave, tpAutor, c), chave, TpEventoCancelamentoEvento, nSeqEvento, det)
}

func conferirChaveNFe55(chave string) error {
	if len(chave) != 44 || chave[20:22] != "55" {
		return fmt.Errorf("sefaz: eventos RTC são só de NF-e modelo 55 (P12-10, rejeição 491)")
	}
	return nil
}

// cnpjAutorRTC: emitente = CNPJ da chave (filial com certificado da matriz);
// destinatário = CNPJ do certificado de quem registra.
func cnpjAutorRTC(chave string, tpAutor int, c *cert.Certificado) string {
	if tpAutor == AutorEmitente {
		return cnpjAutorEvento(chave, c)
	}
	return c.CNPJ()
}

// XMLEventoRTC monta o <evento> sem assinatura — usado por enviarEventoEm e
// pelos testes de XSD.
func XMLEventoRTC(cOrgao string, amb Ambiente, cnpj, chave, tpEvento string, nSeq int, dhEvento, det string) string {
	return fmt.Sprintf(
		`<evento versao="1.00" xmlns="http://www.portalfiscal.inf.br/nfe">`+
			`<infEvento Id="ID%s%s%02d">`+
			`<cOrgao>%s</cOrgao>`+
			`<tpAmb>%s</tpAmb>`+
			`<CNPJ>%s</CNPJ>`+
			`<chNFe>%s</chNFe>`+
			`<dhEvento>%s</dhEvento>`+
			`<tpEvento>%s</tpEvento>`+
			`<nSeqEvento>%d</nSeqEvento>`+
			`<verEvento>1.00</verEvento>`+
			`%s`+
			`</infEvento>`+
			`</evento>`,
		tpEvento, chave, nSeq, cOrgao, string(amb), cnpj, chave, dhEvento, tpEvento, nSeq, det,
	)
}

// enviarEventoEm assina e envia um evento num lote de 1 para o serviço dado
// (SVRS ou AN), com body não empacotado.
func (cl *Cliente) enviarEventoEm(ctx context.Context, c *cert.Certificado, srv Servico, cOrgao, cnpj, chave, tpEvento string, nSeq int, det string) (*RetornoEvento, error) {
	if nSeq < 1 || nSeq > 99 {
		return nil, fmt.Errorf("sefaz: evento %s: nSeqEvento fora de 1-99: %d", tpEvento, nSeq)
	}
	xmlEvento := XMLEventoRTC(cOrgao, cl.amb, cnpj, chave, tpEvento, nSeq, agoraBrasilia(), det)
	eventoAssinado, err := sign.AssinarEvento([]byte(xmlEvento), c)
	if err != nil {
		return nil, fmt.Errorf("sefaz: assinar evento %s: %w", tpEvento, err)
	}
	soapBody := `<nfeDadosMsg xmlns="http://www.portalfiscal.inf.br/nfe/wsdl/NFeRecepcaoEvento4">` +
		fmt.Sprintf(`<envEvento versao="1.00" xmlns="http://www.portalfiscal.inf.br/nfe"><idLote>%d</idLote>`, time.Now().UnixMilli()) +
		string(eventoAssinado) + `</envEvento></nfeDadosMsg>`
	respBody, err := cl.chamar(ctx, srv, soapBody)
	if err != nil {
		return nil, err
	}
	inner, err := extrairEnvelope(respBody)
	if err != nil {
		return nil, err
	}
	var result struct {
		Ret struct {
			RetornoSEFAZ
			InfEvento struct {
				ChNFe   string `xml:"chNFe"`
				NProt   string `xml:"nProt"`
				CStat   string `xml:"cStat"`
				XMotivo string `xml:"xMotivo"`
			} `xml:"retEvento>infEvento"`
		} `xml:"retEnvEvento"`
	}
	if err := xml.Unmarshal(inner, &result); err != nil {
		return nil, fmt.Errorf("sefaz: parse retEnvEvento %s: %w", tpEvento, err)
	}
	r := result.Ret
	return &RetornoEvento{
		RetornoSEFAZ: r.RetornoSEFAZ, ChNFe: r.InfEvento.ChNFe, NProt: r.InfEvento.NProt,
		CStatEvento: r.InfEvento.CStat, XMotivoEvento: r.InfEvento.XMotivo,
		XMLProcEvento: procEventoDaResposta(eventoAssinado, inner),
	}, nil
}

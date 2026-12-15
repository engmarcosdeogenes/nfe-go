package sefaz

import (
	"context"
	"encoding/xml"
	"fmt"
	"time"

	"github.com/engmarcosdeogenes/nfe-go/cert"
	"github.com/engmarcosdeogenes/nfe-go/sign"
)

// agoraBrasilia devolve o instante atual no fuso de Brasília, no formato
// dhEvento exigido pela SEFAZ.
//
// Cuidado: "-03:00" NÃO é placeholder de offset no layout do Go (o de
// referência é "-07:00"), então formatar UTC com ele carimba um horário 3h
// adiantado como se fosse de Brasília — a SEFAZ rejeita com cStat=578
// "A data do evento não pode ser maior que a data do processamento".
func agoraBrasilia() string {
	return time.Now().In(time.FixedZone("BRT", -3*3600)).Format("2006-01-02T15:04:05-07:00")
}

// idInutilizacao monta o Id do infInut: "ID" + cUF(2) + ano(2) + CNPJ(14) +
// mod(2) + serie(3) + nNFIni(9) + nNFFin(9), nessa ordem e com zeros à
// esquerda — pattern ID[0-9]{4}[0-9A-Z]{12}[0-9]{25} do
// leiauteInutNFe_v4.00.xsd. Qualquer desvio volta cStat=215 "Falha no schema
// XML", sem dizer qual campo.
func idInutilizacao(cuf, ano, cnpj, modelo, serie, nNFIni, nNFFin string) string {
	return fmt.Sprintf("ID%s%s%s%s%03s%09s%09s", cuf, ano, cnpj, modelo, serie, nNFIni, nNFFin)
}

// ── Consulta de protocolo ─────────────────────────────────────────────────────

// RetornoConsultaProtocolo é o retorno do NFeConsultaProtocolo.
type RetornoConsultaProtocolo struct {
	RetornoSEFAZ
	ChNFe    string `xml:"chNFe"`
	NProt    string `xml:"nProt"`
	VerAplic string `xml:"verAplic"`
	DhRecbto string `xml:"dhRecbto"`
	// XMLNFeProc: o XML completo da nfeProc retornado pela SEFAZ, se autorizada.
	XMLNFeProc []byte
	// ProcEventos: os procEventoNFe crus que a SEFAZ devolve junto (cancelamento, CC-e...), na
	// ordem do retorno. Ler cada um com LerProcEvento.
	ProcEventos [][]byte
}

// cnpjAutorEvento devolve o CNPJ que vai no <CNPJ> do evento do emitente (cancelamento, CC-e): o do
// emitente da nota, que são os dígitos 7 a 20 da chave. Não pode ser o do certificado, porque uma
// filial pode assinar com o certificado da matriz (mesmo CNPJ-base, 14 dígitos diferentes).
func cnpjAutorEvento(chave string, c *cert.Certificado) string {
	if len(chave) == 44 {
		return chave[6:20]
	}
	return c.CNPJ()
}

// ConsultarProtocolo consulta a situação de uma NF-e pela chave de acesso (44 dígitos).
func (cl *Cliente) ConsultarProtocolo(ctx context.Context, chave string) (*RetornoConsultaProtocolo, error) {
	soapBody := cl.corpoSOAP("http://www.portalfiscal.inf.br/nfe/wsdl/NFeConsultaProtocolo4", "nfeConsultaNF", fmt.Sprintf(
		`<consSitNFe versao="4.00" xmlns="http://www.portalfiscal.inf.br/nfe">`+
			`<tpAmb>%s</tpAmb>`+
			`<xServ>CONSULTAR</xServ>`+
			`<chNFe>%s</chNFe>`+
			`</consSitNFe>`,
		string(cl.amb), chave,
	))

	respBody, err := cl.chamar(ctx, ServicoConsultaProtocolo, soapBody)
	if err != nil {
		return nil, err
	}

	inner, err := extrairEnvelope(respBody)
	if err != nil {
		return nil, err
	}

	type xmlInfProt struct {
		ChNFe    string `xml:"chNFe"`
		NProt    string `xml:"nProt"`
		VerAplic string `xml:"verAplic"`
		DhRecbto string `xml:"dhRecbto"`
		CStat    string `xml:"cStat"`
		XMotivo  string `xml:"xMotivo"`
	}
	type xmlRetCons struct {
		RetornoSEFAZ
		InfProt xmlInfProt `xml:"protNFe>infProt"`
	}
	type xmlResult struct {
		Ret     xmlRetCons `xml:"retConsSitNFe"`
		NFeProc []byte     `xml:",innerxml"` // para capturar nfeProc se presente
	}
	var result xmlResult
	if err := xml.Unmarshal(inner, &result); err != nil {
		return nil, fmt.Errorf("sefaz: parse retConsSitNFe: %w", err)
	}
	procEventos, err := ExtrairProcEventos(inner)
	if err != nil {
		return nil, err
	}

	return &RetornoConsultaProtocolo{
		RetornoSEFAZ: result.Ret.RetornoSEFAZ,
		ChNFe:        result.Ret.InfProt.ChNFe,
		NProt:        result.Ret.InfProt.NProt,
		VerAplic:     result.Ret.InfProt.VerAplic,
		DhRecbto:     result.Ret.InfProt.DhRecbto,
		ProcEventos:  procEventos,
	}, nil
}

// ── Cancelamento (evento 110111) ──────────────────────────────────────────────

// RetornoCancelamento é o retorno do NFeRecepcaoEvento para cancelamento.
// CStat/XMotivo (via RetornoSEFAZ) são do LOTE (ex: 128 "Lote de Evento
// Processado") — o resultado do evento em si (135 registrado, ou rejeição)
// vem em CStatEvento/XMotivoEvento.
type RetornoCancelamento struct {
	RetornoSEFAZ
	ChNFe         string
	NProt         string
	CStatEvento   string
	XMotivoEvento string
	// XMLProcEvento: procEventoNFe (evento assinado + retEvento), vazio se a SEFAZ não devolveu
	// retEvento. Só vale como documento quando CStatEvento é 135/136/155.
	XMLProcEvento []byte
}

// Cancelar cancela uma NF-e autorizada.
// chave: chave de acesso (44 dígitos).
// nProt: número do protocolo de autorização.
// justificativa: texto de 15-255 caracteres.
func (cl *Cliente) Cancelar(ctx context.Context, chave, nProt, justificativa string, c *cert.Certificado) (*RetornoCancelamento, error) {
	justificativa = NormalizarTexto(justificativa)
	if n := tamanhoTexto(justificativa); n < 15 || n > 255 {
		return nil, fmt.Errorf("sefaz: justificativa deve ter entre 15 e 255 caracteres (tem %d)", n)
	}

	dhEvento := agoraBrasilia()
	idEvento := fmt.Sprintf("ID110111%s01", chave)

	// XML do evento antes de assinar
	xmlEvento := fmt.Sprintf(
		`<evento versao="1.00" xmlns="http://www.portalfiscal.inf.br/nfe">`+
			`<infEvento Id="%s">`+
			`<cOrgao>%s</cOrgao>`+
			`<tpAmb>%s</tpAmb>`+
			`<CNPJ>%s</CNPJ>`+
			`<chNFe>%s</chNFe>`+
			`<dhEvento>%s</dhEvento>`+
			`<tpEvento>110111</tpEvento>`+
			`<nSeqEvento>1</nSeqEvento>`+
			`<verEvento>1.00</verEvento>`+
			`<detEvento versao="1.00">`+
			`<descEvento>Cancelamento</descEvento>`+
			`<nProt>%s</nProt>`+
			`<xJust>%s</xJust>`+
			`</detEvento>`+
			`</infEvento>`+
			`</evento>`,
		idEvento, cl.cuf, string(cl.amb), cnpjAutorEvento(chave, c),
		chave, dhEvento, nProt, escaparXML(justificativa),
	)

	eventoAssinado, err := sign.AssinarEvento([]byte(xmlEvento), c)
	if err != nil {
		return nil, fmt.Errorf("sefaz: assinar evento: %w", err)
	}

	soapBody := cl.corpoSOAP("http://www.portalfiscal.inf.br/nfe/wsdl/NFeRecepcaoEvento4", "nfeRecepcaoEvento", fmt.Sprintf(
		`<envEvento versao="1.00" xmlns="http://www.portalfiscal.inf.br/nfe">`+
			`<idLote>%d</idLote>`+
			`%s`+
			`</envEvento>`,
		time.Now().UnixMilli(), string(eventoAssinado),
	))

	respBody, err := cl.chamar(ctx, ServicoRecepcaoEvento, soapBody)
	if err != nil {
		return nil, err
	}

	inner, err := extrairEnvelope(respBody)
	if err != nil {
		return nil, err
	}

	type xmlInfEvento struct {
		ChNFe   string `xml:"chNFe"`
		NProt   string `xml:"nProt"`
		CStat   string `xml:"cStat"`
		XMotivo string `xml:"xMotivo"`
	}
	type xmlRetEvento struct {
		RetornoSEFAZ
		InfEvento xmlInfEvento `xml:"retEvento>infEvento"`
	}
	type xmlResult struct {
		Ret xmlRetEvento `xml:"retEnvEvento"`
	}
	var result xmlResult
	if err := xml.Unmarshal(inner, &result); err != nil {
		return nil, fmt.Errorf("sefaz: parse retEnvEvento: %w", err)
	}

	ret := result.Ret
	procEvento := procEventoDaResposta(eventoAssinado, inner)
	return &RetornoCancelamento{
		RetornoSEFAZ:  ret.RetornoSEFAZ,
		ChNFe:         ret.InfEvento.ChNFe,
		NProt:         ret.InfEvento.NProt,
		CStatEvento:   ret.InfEvento.CStat,
		XMotivoEvento: ret.InfEvento.XMotivo,
		XMLProcEvento: procEvento,
	}, nil
}

// ── Carta de Correção Eletrônica (evento 110110) ──────────────────────────────

// XCondUsoCartaCorrecao é o texto de condição de uso da CC-e. É uma
// ENUMERAÇÃO no leiauteCCe_v1.00.xsd, não texto livre: qualquer caractere
// fora do lugar (já aconteceu com uma vírgula depois de "Convenio S/N")
// derruba tudo com cStat=215 "Falha no schema XML". Copiar do XSD, nunca
// digitar à mão.
const XCondUsoCartaCorrecao = "A Carta de Correcao e disciplinada pelo paragrafo 1o-A do art. 7o do Convenio S/N, de 15 de dezembro de 1970 e pode ser utilizada para regularizacao de erro ocorrido na emissao de documento fiscal, desde que o erro nao esteja relacionado com: I - as variaveis que determinam o valor do imposto tais como: base de calculo, aliquota, diferenca de preco, quantidade, valor da operacao ou da prestacao; II - a correcao de dados cadastrais que implique mudanca do remetente ou do destinatario; III - a data de emissao ou de saida."

// RetornoCartaCorrecao é o retorno do NFeRecepcaoEvento para CC-e.
// CStatEvento/XMotivoEvento são o resultado do evento em si (135 registrado,
// ou rejeição) — RetornoSEFAZ embutido é o status do LOTE.
type RetornoCartaCorrecao struct {
	RetornoSEFAZ
	NProt         string
	CStatEvento   string
	XMotivoEvento string
	// XMLProcEvento: procEventoNFe (evento assinado + retEvento) — o arquivo da CC-e para guardar
	// e entregar. Vazio se a SEFAZ não devolveu retEvento.
	XMLProcEvento []byte
}

// CartaCorrecao envia uma Carta de Correção Eletrônica (CC-e, tpEvento=110110).
// chNFe: chave de acesso (44 dígitos) — os 2 primeiros dígitos determinam a UF roteadora.
// xCorrecao: descrição da correção (15-1000 caracteres).
// xCondUso: condição de uso — usar XCondUsoCartaCorrecao.
// nSeqEvento: sequencial da CC-e para esta NF-e (1-20).
func CartaCorrecao(c *cert.Certificado, chNFe, xCorrecao, xCondUso string, nSeqEvento int, amb Ambiente) (*RetornoCartaCorrecao, error) {
	if len(chNFe) != 44 {
		return nil, fmt.Errorf("sefaz: chNFe deve ter 44 dígitos (tem %d)", len(chNFe))
	}
	cl, clErr := NovoCliente(chNFe[:2], amb, c)
	if clErr != nil {
		return nil, fmt.Errorf("sefaz: CartaCorrecao: criar cliente: %w", clErr)
	}
	return cl.CartaCorrecao(context.Background(), c, chNFe, xCorrecao, xCondUso, nSeqEvento)
}

// CartaCorrecao é a CC-e pelo Cliente (UF do cliente = cOrgao). xCorrecao passa
// por NormalizarTexto antes da conferência de tamanho; o texto que vale é o normalizado.
func (cl *Cliente) CartaCorrecao(ctx context.Context, c *cert.Certificado, chNFe, xCorrecao, xCondUso string, nSeqEvento int) (*RetornoCartaCorrecao, error) {
	xCorrecao = NormalizarTexto(xCorrecao)
	if n := tamanhoTexto(xCorrecao); n < 15 {
		return nil, fmt.Errorf("sefaz: xCorrecao deve ter no mínimo 15 caracteres (tem %d)", n)
	} else if n > 1000 {
		return nil, fmt.Errorf("sefaz: xCorrecao deve ter no máximo 1000 caracteres (tem %d)", n)
	}
	if len(chNFe) != 44 {
		return nil, fmt.Errorf("sefaz: chNFe deve ter 44 dígitos (tem %d)", len(chNFe))
	}
	cuf, amb := cl.cuf, cl.amb

	dhEvento := agoraBrasilia()
	idEvento := fmt.Sprintf("ID110110%s%02d", chNFe, nSeqEvento)

	xmlEvento := fmt.Sprintf(
		`<evento versao="1.00" xmlns="http://www.portalfiscal.inf.br/nfe">`+
			`<infEvento Id="%s">`+
			`<cOrgao>%s</cOrgao>`+
			`<tpAmb>%s</tpAmb>`+
			`<CNPJ>%s</CNPJ>`+
			`<chNFe>%s</chNFe>`+
			`<dhEvento>%s</dhEvento>`+
			`<tpEvento>110110</tpEvento>`+
			`<nSeqEvento>%d</nSeqEvento>`+
			`<verEvento>1.00</verEvento>`+
			`<detEvento versao="1.00">`+
			`<descEvento>Carta de Correcao</descEvento>`+
			`<xCorrecao>%s</xCorrecao>`+
			`<xCondUso>%s</xCondUso>`+
			`</detEvento>`+
			`</infEvento>`+
			`</evento>`,
		idEvento, cuf, string(amb), cnpjAutorEvento(chNFe, c),
		chNFe, dhEvento, nSeqEvento, escaparXML(xCorrecao), escaparXML(NormalizarTexto(xCondUso)),
	)

	eventoAssinado, err := sign.AssinarEvento([]byte(xmlEvento), c)
	if err != nil {
		return nil, fmt.Errorf("sefaz: assinar CC-e: %w", err)
	}

	soapBody := cl.corpoSOAP("http://www.portalfiscal.inf.br/nfe/wsdl/NFeRecepcaoEvento4", "nfeRecepcaoEvento", fmt.Sprintf(
		`<envEvento versao="1.00" xmlns="http://www.portalfiscal.inf.br/nfe">`+
			`<idLote>%d</idLote>`+
			`%s`+
			`</envEvento>`,
		time.Now().UnixMilli(), string(eventoAssinado),
	))

	respBody, err := cl.chamar(ctx, ServicoRecepcaoEvento, soapBody)
	if err != nil {
		return nil, err
	}

	inner, err := extrairEnvelope(respBody)
	if err != nil {
		return nil, err
	}

	type xmlInfEvento struct {
		NProt   string `xml:"nProt"`
		CStat   string `xml:"cStat"`
		XMotivo string `xml:"xMotivo"`
	}
	type xmlRetEvento struct {
		RetornoSEFAZ
		InfEvento xmlInfEvento `xml:"retEvento>infEvento"`
	}
	type xmlResult struct {
		Ret xmlRetEvento `xml:"retEnvEvento"`
	}
	var result xmlResult
	if err := xml.Unmarshal(inner, &result); err != nil {
		return nil, fmt.Errorf("sefaz: parse retEnvEvento CC-e: %w", err)
	}
	procEvento := procEventoDaResposta(eventoAssinado, inner)

	return &RetornoCartaCorrecao{
		RetornoSEFAZ:  result.Ret.RetornoSEFAZ,
		NProt:         result.Ret.InfEvento.NProt,
		CStatEvento:   result.Ret.InfEvento.CStat,
		XMotivoEvento: result.Ret.InfEvento.XMotivo,
		XMLProcEvento: procEvento,
	}, nil
}

// procEventoDaResposta monta o procEventoNFe a partir do evento enviado e do primeiro retEvento do
// retEnvEvento. Sem retEvento (lote rejeitado inteiro) devolve nil. Nunca falha: o evento pode já
// estar registrado na SEFAZ, e perder o resultado por causa do arquivo seria pior que ficar sem ele
// (dá para buscar depois pela consulta de protocolo).
func procEventoDaResposta(eventoAssinado, retEnvEvento []byte) []byte {
	rets, err := extrairElementos(retEnvEvento, "retEvento")
	if err != nil || len(rets) == 0 {
		return nil
	}
	return MontarProcEventoNFe(eventoAssinado, rets[0])
}

// ── Manifestação do destinatário (eventos 210210 / 210200 / 210220 / 210240) ──

// RetornoManifestacao é o retorno do NFeRecepcaoEvento para manifestação do destinatário.
type RetornoManifestacao struct {
	RetornoSEFAZ
	ChNFe         string
	NProt         string
	CStatEvento   string
	XMotivoEvento string
}

// tiposManifestacao mapeia o identificador curto para tpEvento + descEvento.
var tiposManifestacao = map[string]struct {
	TpEvento  string
	Desc      string
	ExigeJust bool
}{
	// descEvento SEM acento: o XSD do AN (confRecebto/e2102xx, NT 2012/002) só aceita
	// essas grafias; com acento a SEFAZ devolve 493 "Evento não atende o Schema XML especifico".
	"ciencia":         {"210210", "Ciencia da Operacao", false},
	"confirmacao":     {"210200", "Confirmacao da Operacao", false},
	"desconhecimento": {"210220", "Desconhecimento da Operacao", false},
	"nao_realizada":   {"210240", "Operacao nao Realizada", true},
}

// Manifestar registra uma manifestação do destinatário para uma NF-e recebida.
// cnpj: CNPJ do destinatário (só dígitos).
// chave: chave de acesso (44 dígitos).
// tipo: "ciencia" | "confirmacao" | "desconhecimento" | "nao_realizada".
// justificativa: obrigatório para "nao_realizada" (15-255 chars), ignorado nos demais.
func (cl *Cliente) Manifestar(ctx context.Context, cnpj, chave, tipo, justificativa string, c *cert.Certificado) (*RetornoManifestacao, error) {
	cfg, ok := tiposManifestacao[tipo]
	if !ok {
		return nil, fmt.Errorf("sefaz: tipo de manifestação inválido: %q (use ciencia|confirmacao|desconhecimento|nao_realizada)", tipo)
	}
	justificativa = NormalizarTexto(justificativa)
	if n := tamanhoTexto(justificativa); cfg.ExigeJust && (n < 15 || n > 255) {
		return nil, fmt.Errorf("sefaz: justificativa deve ter entre 15 e 255 caracteres para nao_realizada (tem %d)", n)
	}

	dhEvento := agoraBrasilia()
	idEvento := fmt.Sprintf("ID%s%s01", cfg.TpEvento, chave)

	detEvento := fmt.Sprintf(`<detEvento versao="1.00"><descEvento>%s</descEvento>`, cfg.Desc)
	if cfg.ExigeJust {
		detEvento += fmt.Sprintf(`<xJust>%s</xJust>`, escaparXML(justificativa))
	}
	detEvento += `</detEvento>`

	xmlEvento := fmt.Sprintf(
		`<evento versao="1.00" xmlns="http://www.portalfiscal.inf.br/nfe">`+
			`<infEvento Id="%s">`+
			`<cOrgao>91</cOrgao>`+
			`<tpAmb>%s</tpAmb>`+
			`<CNPJ>%s</CNPJ>`+
			`<chNFe>%s</chNFe>`+
			`<dhEvento>%s</dhEvento>`+
			`<tpEvento>%s</tpEvento>`+
			`<nSeqEvento>1</nSeqEvento>`+
			`<verEvento>1.00</verEvento>`+
			`%s`+
			`</infEvento>`+
			`</evento>`,
		idEvento, string(cl.amb), cnpj, chave, dhEvento, cfg.TpEvento, detEvento,
	)

	eventoAssinado, err := sign.AssinarEvento([]byte(xmlEvento), c)
	if err != nil {
		return nil, fmt.Errorf("sefaz: assinar evento manifestação: %w", err)
	}

	// Manifestação do destinatário (cOrgao 91) é registrada no Ambiente
	// Nacional, não no autorizador da UF: mandada ao webservice de eventos
	// da SEFAZ-GO o lote voltava rejeitado e nenhuma manifestação era gravada
	// (cStat só no lote, sem retEvento). Mesmo envelope do EPEC/eventos RTC
	// do AN: nfeDadosMsg direto no Body (o WSDL do AN não é empacotado) e
	// SOAPAction nfeRecepcaoEventoNF.
	soapBody := fmt.Sprintf(
		`<nfeDadosMsg xmlns="http://www.portalfiscal.inf.br/nfe/wsdl/NFeRecepcaoEvento4">`+
			`<envEvento versao="1.00" xmlns="http://www.portalfiscal.inf.br/nfe">`+
			`<idLote>%d</idLote>`+
			`%s`+
			`</envEvento>`+
			`</nfeDadosMsg>`,
		time.Now().UnixMilli(), string(eventoAssinado),
	)

	respBody, err := cl.chamar(ctx, ServicoRecepcaoEventoAN, soapBody)
	if err != nil {
		return nil, err
	}

	inner, err := extrairEnvelope(respBody)
	if err != nil {
		return nil, err
	}

	type xmlInfEvento struct {
		ChNFe   string `xml:"chNFe"`
		NProt   string `xml:"nProt"`
		CStat   string `xml:"cStat"`
		XMotivo string `xml:"xMotivo"`
	}
	type xmlRetEvento struct {
		RetornoSEFAZ
		InfEvento xmlInfEvento `xml:"retEvento>infEvento"`
	}
	type xmlResult struct {
		Ret xmlRetEvento `xml:"retEnvEvento"`
	}
	var result xmlResult
	if err := xml.Unmarshal(inner, &result); err != nil {
		return nil, fmt.Errorf("sefaz: parse retEnvEvento manifestação: %w", err)
	}

	ret := result.Ret
	return &RetornoManifestacao{
		RetornoSEFAZ:  ret.RetornoSEFAZ,
		ChNFe:         ret.InfEvento.ChNFe,
		NProt:         ret.InfEvento.NProt,
		CStatEvento:   ret.InfEvento.CStat,
		XMotivoEvento: ret.InfEvento.XMotivo,
	}, nil
}

// ── Inutilização ──────────────────────────────────────────────────────────────

// RetornoInutilizacao é o retorno do NFeInutilizacao. cStat/xMotivo (102 =
// "Inutilização de número homologada", ou rejeição) só existem dentro de
// infInut na resposta real — RetornoSEFAZ embutido aqui NÃO é preenchido
// (não existe cStat solto em retInutNFe), por isso os campos próprios abaixo.
type RetornoInutilizacao struct {
	RetornoSEFAZ
	NProt   string
	CStat   string
	XMotivo string
}

// ResultadoInutilizacao contém o resultado de uma faixa individual em InutilizarLote.
type ResultadoInutilizacao struct {
	NIni      int
	NFin      int
	Protocolo string
	Erro      error
}

// inutilizarFaixa executa a inutilização de uma única faixa com ano explícito.
// Compartilhado por Inutilizar (que computa ano do relógio) e InutilizarLote.
// modelo: "55" (NF-e) ou "65" (NFC-e) — entra tanto no Id quanto no <mod>.
func (cl *Cliente) inutilizarFaixa(ctx context.Context, c *cert.Certificado, cnpj, ano, modelo, serie, nNFIni, nNFFin, justificativa string) (*RetornoInutilizacao, error) {
	justificativa = NormalizarTexto(justificativa)
	if n := tamanhoTexto(justificativa); n < 15 || n > 255 {
		return nil, fmt.Errorf("sefaz: justificativa deve ter entre 15 e 255 caracteres (tem %d)", n)
	}

	idInut := idInutilizacao(cl.cuf, ano, cnpj, modelo, serie, nNFIni, nNFFin)

	xmlInut := fmt.Sprintf(
		`<inutNFe versao="4.00" xmlns="http://www.portalfiscal.inf.br/nfe">`+
			`<infInut Id="%s">`+
			`<tpAmb>%s</tpAmb>`+
			`<xServ>INUTILIZAR</xServ>`+
			`<cUF>%s</cUF>`+
			`<ano>%s</ano>`+
			`<CNPJ>%s</CNPJ>`+
			`<mod>%s</mod>`+
			`<serie>%s</serie>`+
			`<nNFIni>%s</nNFIni>`+
			`<nNFFin>%s</nNFFin>`+
			`<xJust>%s</xJust>`+
			`</infInut>`+
			`</inutNFe>`,
		idInut, string(cl.amb), cl.cuf, ano, cnpj, modelo,
		serie, nNFIni, nNFFin, escaparXML(justificativa),
	)

	inutAssinado, err := sign.AssinarInutilizacao([]byte(xmlInut), c)
	if err != nil {
		return nil, fmt.Errorf("sefaz: assinar inutilização: %w", err)
	}

	soapBody := cl.corpoSOAP("http://www.portalfiscal.inf.br/nfe/wsdl/NFeInutilizacao4", "nfeInutilizacaoNF", string(inutAssinado))

	respBody, err := cl.chamar(ctx, ServicoInutilizacao, soapBody)
	if err != nil {
		return nil, err
	}

	inner, err := extrairEnvelope(respBody)
	if err != nil {
		return nil, err
	}

	type xmlInfInut struct {
		NProt   string `xml:"nProt"`
		CStat   string `xml:"cStat"`
		XMotivo string `xml:"xMotivo"`
	}
	type xmlRetInut struct {
		RetornoSEFAZ
		InfInut xmlInfInut `xml:"infInut"`
	}
	type xmlResult struct {
		Ret xmlRetInut `xml:"retInutNFe"`
	}
	var result xmlResult
	if err := xml.Unmarshal(inner, &result); err != nil {
		return nil, fmt.Errorf("sefaz: parse retInutNFe: %w", err)
	}

	return &RetornoInutilizacao{
		RetornoSEFAZ: result.Ret.RetornoSEFAZ,
		NProt:        result.Ret.InfInut.NProt,
		CStat:        result.Ret.InfInut.CStat,
		XMotivo:      result.Ret.InfInut.XMotivo,
	}, nil
}

// Inutilizar inutiliza uma faixa de números de NF-e/NFC-e (ano-calendário corrente).
// modelo: "55" (NF-e) ou "65" (NFC-e). serie: série (ex: "1"), nNFIni/nNFFin: faixa numérica (ex: "1", "10").
// justificativa: 15-255 caracteres.
func (cl *Cliente) Inutilizar(ctx context.Context, cnpj, modelo, serie, nNFIni, nNFFin, justificativa string, c *cert.Certificado) (*RetornoInutilizacao, error) {
	ano := fmt.Sprintf("%02d", time.Now().Year()%100)
	return cl.inutilizarFaixa(ctx, c, cnpj, ano, modelo, serie, nNFIni, nNFFin, justificativa)
}

// InutilizarLote inutiliza múltiplas faixas de numeração sequencialmente, sem abortar no primeiro erro.
// cuf: código IBGE da UF emitente (2 dígitos, ex: "52" para GO). cnpj: 14 dígitos do emitente.
// ano: 2 dígitos do ano-calendário (ex: "26" para 2026). modelo: "55" ou "65".
// Cada índice i representa a faixa [nIniList[i], nFinList[i]] com justificativa xJustList[i].
func InutilizarLote(c *cert.Certificado, cuf, cnpj, ano, modelo, serie string, nIniList []int, nFinList []int, xJustList []string, amb Ambiente) ([]ResultadoInutilizacao, error) {
	if len(nIniList) != len(nFinList) || len(nIniList) != len(xJustList) {
		return nil, fmt.Errorf("sefaz: InutilizarLote: nIniList(%d), nFinList(%d) e xJustList(%d) devem ter o mesmo tamanho",
			len(nIniList), len(nFinList), len(xJustList))
	}

	cl, err := NovoCliente(cuf, amb, c)
	if err != nil {
		return nil, fmt.Errorf("sefaz: InutilizarLote: criar cliente: %w", err)
	}

	ctx := context.Background()
	resultados := make([]ResultadoInutilizacao, len(nIniList))
	for i := range nIniList {
		r := ResultadoInutilizacao{NIni: nIniList[i], NFin: nFinList[i]}
		ret, err := cl.inutilizarFaixa(ctx, c, cnpj, ano, modelo, serie,
			fmt.Sprintf("%d", nIniList[i]),
			fmt.Sprintf("%d", nFinList[i]),
			xJustList[i],
		)
		if err != nil {
			r.Erro = err
		} else {
			r.Protocolo = ret.NProt
		}
		resultados[i] = r
	}
	return resultados, nil
}

// ── Status do Serviço ─────────────────────────────────────────────────────────

// RetornoStatusServico é o retorno do NFeStatusServico.
type RetornoStatusServico struct {
	RetornoSEFAZ
	// DhRetorno: previsão de retorno em caso de indisponibilidade.
	DhRetorno string `xml:"dhRetorno"`
	// TMed: tempo médio de resposta em segundos.
	TMed string `xml:"tMed"`
}

// StatusServico consulta a disponibilidade do webservice SEFAZ.
func (cl *Cliente) StatusServico(ctx context.Context) (*RetornoStatusServico, error) {
	soapBody := cl.corpoSOAP("http://www.portalfiscal.inf.br/nfe/wsdl/NFeStatusServico4", "nfeStatusServicoNF", fmt.Sprintf(
		`<consStatServ versao="4.00" xmlns="http://www.portalfiscal.inf.br/nfe">`+
			`<tpAmb>%s</tpAmb>`+
			`<cUF>%s</cUF>`+
			`<xServ>STATUS</xServ>`+
			`</consStatServ>`,
		string(cl.amb), cl.cuf,
	))

	respBody, err := cl.chamar(ctx, ServicoStatusServico, soapBody)
	if err != nil {
		return nil, err
	}

	inner, err := extrairEnvelope(respBody)
	if err != nil {
		return nil, err
	}

	type xmlRetStat struct {
		RetornoSEFAZ
		DhRetorno string `xml:"dhRetorno"`
		TMed      string `xml:"tMed"`
	}
	type xmlResult struct {
		Ret xmlRetStat `xml:"retConsStatServ"`
	}
	var result xmlResult
	if err := xml.Unmarshal(inner, &result); err != nil {
		return nil, fmt.Errorf("sefaz: parse retConsStatServ: %w", err)
	}

	return &RetornoStatusServico{
		RetornoSEFAZ: result.Ret.RetornoSEFAZ,
		DhRetorno:    result.Ret.DhRetorno,
		TMed:         result.Ret.TMed,
	}, nil
}

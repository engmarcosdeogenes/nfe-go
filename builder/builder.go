package builder

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha1"
	"encoding/base64"
	"encoding/hex"
	"encoding/xml"
	"fmt"
	"math"
	"math/bits"
	"reflect"
	"strconv"
	"strings"
	"time"
)

// QR Code NFC-e: implementadas as versões 2.00 (NT 2015.002 e revisões) e
// 3.00 (manual v6.0, mar/2025). A versão 1.00 (campo signAC, incluía
// cDest/vICMS/dIEDest) está obsoleta desde 2017 e é rejeitada pela SEFAZ.

// QR Code NFC-e versões aceitas em EntradaNFe.QRVersao (Manual DANFE NFC-e e
// QR Code v6.0, seções 4.3 e 4.4). A 3.00 não usa CSC: online é só
// chave|3|tpAmb e a contingência offline leva assinatura RSA-SHA1 dos
// parâmetros com o mesmo certificado que assina a nota.
const (
	QRVersao2 = "2"
	QRVersao3 = "3"
)

// inicioValorLiquidoProducao: entrada em produção da NT 2026.008 v1.00. Antes
// disso o schema de produção não tem os campos e a SEFAZ rejeita com 225.
var inicioValorLiquidoProducao = time.Date(2026, 11, 3, 0, 0, 0, 0, time.FixedZone("BRT", -3*3600))

// gerarValorLiquido decide itens e total juntos: nunca um sem o outro.
func gerarValorLiquido(e EntradaNFe) bool {
	switch e.ValorLiquido {
	case "sim":
		return true
	case "nao":
		return false
	}
	return e.TpAmb != "1" || !e.DhEmi.Before(inicioValorLiquidoProducao)
}

// ── Input ─────────────────────────────────────────────────────────────────────
// EntradaNFe é a struct de alto nível que o caller preenche.
// O builder converte ela para NFe (schema SEFAZ).

type EntradaNFe struct {
	// Identificação
	Serie  string    // ex: "1"
	NNF    string    // número da nota ex: "42"
	DhEmi  time.Time // data/hora de emissão
	NatOp  string    // "VENDA DE MERCADORIA"
	TpAmb  string    // "1"=produção "2"=homologação
	FinNFe string    // "1"=normal
	// TpNFDebito/TpNFCredito (NT 2025.002 B25.1/B25.2): tipo da nota de débito
	// (finNFe=6) ou de crédito (finNFe=5). Fora dessas finalidades ficam vazios.
	TpNFDebito  string
	TpNFCredito string
	TpNF        string // "0"=entrada "1"=saída; vazio = "1"
	IndFinal    string // "1"=consumidor final
	IndPres     string // "1"=presencial

	// Modo de emissão — padrão "1" (normal). Use "5" para FS-DA (contingência offline).
	TpEmis string // "1"=normal "5"=FS-DA
	DhCont string // data/hora entrada em contingência ISO8601 (obrigatório quando TpEmis="5")
	XJust  string // justificativa contingência ≥15 chars (obrigatório quando TpEmis="5")

	// Modelo do documento: "55"=NF-e (padrão), "65"=NFC-e
	Mod string

	// NFC-e — obrigatório quando Mod="65" (fornecido pela SEFAZ estadual)
	CSC             string // Código de Segurança do Contribuinte
	CSCId           string // identificador do CSC com zeros à esquerda (ex: "000001")
	UrlConsultaNFCe string // URL base da SEFAZ estadual (ex: "https://www.sefaz.go.gov.br/...")
	// UrlChaveNFCe vai na tag <urlChave> (consulta por chave). Algumas UFs (ex.: GO)
	// exigem URL diferente da do QR Code (cStat 878). Vazio = usa UrlConsultaNFCe.
	UrlChaveNFCe string
	// QRVersao escolhe o leiaute do QR Code: "2" (padrão, exige CSC/CSCId) ou
	// "3" (sem CSC; contingência offline assinada pelo certificado).
	QRVersao string

	// ValorLiquido controla vUnComLiq/vProdLiq/vProdLiqTot (NT 2026.008):
	// "" = automático (homologação sempre; produção a partir de
	// 03/11/2026 00:00 -03:00), "sim" força, "nao" suprime.
	ValorLiquido string

	// Referência à NF-e original — obrigatório quando FinNFe="2" (complementar) ou "4" (devolução)
	ChaveNFeRef string // chave de acesso 44 dígitos da NF-e referenciada

	Emitente  EntradaEmitente
	Dest      EntradaDest
	AutXML    []EntradaAutXML // terceiros autorizados a baixar o XML da nota
	Itens     []EntradaItem
	Frete     EntradaFrete
	Pagamento []EntradaPagamento
	// Cobranca = grupo Y (fatura + duplicatas). Só NF-e 55; nil = sem <cobr>.
	Cobranca *EntradaCobranca
	InfCpl   string // informações complementares

	// RespTec — responsável técnico pelo sistema emissor (NT 2015/002).
	// Opcional no schema, mas algumas SEFAZ tratam como obrigatório na
	// prática. Preencher todos os 4 campos ou nenhum.
	RespTecCNPJ    string
	RespTecContato string
	RespTecEmail   string
	RespTecFone    string
}

// EntradaCobranca é o grupo Y do MOC 7.0 (Anexo I): fatura e duplicatas.
type EntradaCobranca struct {
	NFat       string  // número da fatura (ex.: número da nota)
	VOrig      float64 // valor original da fatura
	VDesc      float64 // desconto da fatura
	VLiq       float64 // valor líquido; zero = VOrig - VDesc
	Duplicatas []EntradaDuplicata
}

type EntradaDuplicata struct {
	NDup  string    // "001", "002"...; vazio = numerado pela posição
	DVenc time.Time // vencimento (só a data conta)
	VDup  float64
}

type EntradaEmitente struct {
	CNPJ     string
	Nome     string
	Fantasia string
	IE       string
	CRT      string // "1", "2", "3" ou "4" (MEI)
	// TpRegimeIBSCBS (NT 2026.005, C21a): "" = omitido. "1" só com CRT 1/2
	// (opção pelo regime regular); "2", "3" e "4" só com CRT 3 (Regime Normal
	// com opção pendente pelo Simples).
	TpRegimeIBSCBS string
	End            EntradaEndereco
}

// EntradaAutXML identifica 1 terceiro autorizado a baixar o XML — CNPJ ou CPF.
type EntradaAutXML struct {
	CNPJ string
	CPF  string
}

type EntradaDest struct {
	CNPJ      string // preencher CNPJ ou CPF
	CPF       string
	Nome      string
	IE        string
	IndIEDest string // "1", "2" ou "9"
	Email     string
	End       EntradaEndereco
}

type EntradaEndereco struct {
	Logradouro  string
	Numero      string
	Complemento string
	Bairro      string
	CodigoMun   string // código IBGE 7 dígitos
	Municipio   string
	UF          string
	CEP         string
	Pais        string // "1058" = Brasil
	NomePais    string // "Brasil"
	Fone        string
}

type EntradaItem struct {
	CProd  string // código interno do produto
	CEAN   string // código de barras EAN-13 (ou "SEM GTIN")
	Nome   string
	NCM    string // ex: "73089090" para estruturas metálicas
	CEST   string // Código Especificador da Substituição Tributária — vazio se não aplicável
	CFOP   string // ex: "5102"
	CBenef string // código de benefício fiscal (Convênio ICMS 190/17) -- vazio se o item não tem benefício
	// CAtivSN (NT 2026.005, I17d): "01","02","03","04" ou "90". Obrigatório nos
	// itens com IBSCBS quando CRT 1/2, ou CRT 3 com TpRegimeIBSCBS 2/3/4.
	CAtivSN    string
	Unidade    string // "UN", "KG", "M2", etc.
	Quantidade float64
	VUnitario  float64
	VDesconto  float64
	ICMS       EntradaICMS
	IPI        *EntradaIPI    // nil = sem IPI
	IBSCBS     *EntradaIBSCBS // nil = sem grupo IBS/CBS (obrigatório em homologação desde 01/07/2026 pra CRT=3)
	PISCofins  EntradaPISCofins
	// ICMSUFDest = DIFAL (EC 87/2015) -- só quando o destinatário é consumidor
	// final não contribuinte em outro Estado. nil = sem DIFAL (venda interna,
	// venda interestadual pra revenda, ou Simples Nacional -- ver comentário
	// em ICMSUFDest no tipos.go).
	ICMSUFDest *EntradaICMSUFDest
	// VTotTrib: valor aproximado dos tributos do item (Lei 12.741/2012, tag
	// imposto/vTotTrib), calculado por quem chama (tabela IBPT). 0 = não
	// informa; o total W16a é a soma dos itens (rejeição 685).
	VTotTrib float64
}

// EntradaICMSUFDest informa as alíquotas do DIFAL -- alíquota interna do UF
// de destino e interestadual variam por produto/UF/regime, sem default
// seguro pra chutar (mesma filosofia de EntradaIBSCBS): quem chama informa,
// tipicamente a partir de um cadastro de "ICMS por UF de destino" mantido
// pela empresa.
type EntradaICMSUFDest struct {
	AliqInterna       float64 // pICMSUFDest -- alíquota interna do UF de destino pro produto
	AliqInterestadual float64 // pICMSInter -- alíquota interestadual (4/7/12%, tabela CONFAZ)
	AliqFCP           float64 // pFCPUFDest -- Fundo de Combate à Pobreza do UF de destino, 0 se não houver
}

// EntradaPISCofins sobrepõe o CST/alíquota de PIS/COFINS do item -- CST vazio
// mantém o comportamento antigo (07=isento pro Simples, 01@0.65/3.00 pro
// Regime Normal). AliqPIS/AliqCOFINS só valem quando o CST exige alíquota
// (01, 02, 99); CSTs de não-tributação (04-09, 49...) ignoram os dois.
type EntradaPISCofins struct {
	CST        string
	AliqPIS    float64
	AliqCOFINS float64
	// Omitir emite o item sem os grupos PIS e COFINS (opcionais para dhEmi >=
	// 2027, NT 2025.002). vPIS/vCOFINS do item valem 0: o ICMSTot recebe 0.00
	// e nada é subtraído da vBC de IBS/CBS. A lib não decide por data.
	Omitir bool
	// ZerarBC, em PISOutr/COFINSOutr (ex.: CST 74), emite vBC=0.00,
	// pPIS/pCOFINS=0.00 e vPIS/vCOFINS=0.00 mesmo com valor no item.
	ZerarBC bool
}

// EntradaIBSCBS informa a tributação IBS/CBS do item (NT 2025.002-RTC).
// CST e ClassTrib vêm da tabela oficial publicada em nfe.fazenda.gov.br >
// Documentos > Diversos (Anexo III cClassTrib) -- não tem default seguro
// aqui, quem chama informa. Alíquotas idem: variam por UF/Município/período
// de transição, sem valor universal pra chutar.
type EntradaIBSCBS struct {
	CST        string
	ClassTrib  string
	AliqIBSUF  float64 // % de competência da UF
	AliqIBSMun float64 // % de competência do Município
	AliqCBS    float64 // %
	// AliqIBSSN/AliqCBSSN (NT 2026.005): alíquotas efetivas do Simples Nacional
	// em % (pIBSSN/pCBSSN, até 4 casas); vIBSSN/vCBSSN = vBC x alíquota. Só
	// valem quando o regime do emitente manda gTribSN (ver FormaIBSCBS).
	AliqIBSSN float64
	AliqCBSSN float64
	// Forma: nil = a biblioteca decide pela tabela 2.3 da NT 2026.005 a partir
	// de (CRT, TpRegimeIBSCBS). Não nil substitui a tabela — para devolução e
	// retorno por recusa (finNFe 4, 5 com tpNFCredito 03/06, 6 com tpNFDebito
	// 09), cujo IBSCBS deve espelhar o item da nota referenciada (NT §2.4).
	Forma *FormaIBSCBS
	// PercentualReducao — grupo gRed (redução de alíquota, LC 214/25 art.
	// 125 e Anexos II-X: saúde/educação/insumo agropecuário/cultura em
	// 60%, cesta básica/produtos in natura em 100%). 0 = sem redução
	// (comportamento de sempre). Quem chama informa -- não tem tabela
	// NCM/serviço->percentual embutida na lib, mesma filosofia do resto
	// deste struct.
	PercentualReducao float64
}

// FormaIBSCBS descreve quais grupos o item leva (override da tabela 2.3).
type FormaIBSCBS struct {
	GIBSCBS    bool // emite gIBSCBS
	AliqZerada bool // gIBSCBS com pIBSUF/pIBSMun/pCBS = 0 (CRT 2 sem regime regular)
	IBSSN      bool // gTribSN/gIBSSN (exige CBSSN)
	CBSSN      bool // gTribSN/gCBSSN
}

type EntradaICMS struct {
	// Orig é a origem da mercadoria (tabela A do Anexo do Convênio s/n de
	// 1970, campo orig): "0".."8". Vazio = "0" (nacional). Vale para CST e
	// CSOSN. Com CST de 3 dígitos ("200"), o 1º dígito vira a origem quando
	// Orig está vazio; Orig preenchido tem prioridade.
	Orig string
	// Regime Normal
	CST    string  // "00", "10", "20", "30", "40", "41", "50", "51", "60", "70"
	ModBC  string  // "3" = valor da operação
	PRedBC float64 // % redução de BC (CST 20, 51, 70)
	Aliq   float64 // alíquota %
	// PDif: % do diferimento (CST 51). 100 = diferimento total (vICMS 0).
	PDif float64
	// Simples Nacional
	CSOSN string // "102", "400", "500", etc.
	// ST prospectivo (CST 10, 30, 70; CSOSN 201, 202). ModBCST vazio = "4"
	// (MVA); pMVAST só vai no XML com modBCST 4 (rejeições 932/933).
	ModBCST  string
	PMVAST   float64
	PRedBCST float64 // % de redução da BC do ST
	AliqST   float64
	// ST retido anteriormente (CST 60 no Regime Normal, CSOSN 500 no Simples)
	VBCSTRet   float64
	PST        float64 // alíquota suportada pelo consumidor final (schema: pST)
	VICMSSTRet float64
	// Desoneração
	VICMSDeson float64
	MotDesICMS string
}

type EntradaIPI struct {
	CEnq string // código de enquadramento
	CST  string // "50"=tributado por alíq, "99"=outros
	Aliq float64
}

// EntradaFrete é o grupo X (transporte) mais os valores de frete, seguro e
// outras despesas, que o builder rateia entre os itens (ver ratearFrete).
// Tudo além de Modalidade/VFrete é opcional; sem nada, a nota sai como antes.
type EntradaFrete struct {
	Modalidade string // "0"=CIF "1"=FOB "2"=terceiros "3"=próprio remetente "4"=próprio destinatário "9"=sem frete (padrão)
	VFrete     float64
	VSeg       float64 // seguro: rateado nos itens, soma no vNF
	VOutro     float64 // outras despesas acessórias: idem

	Transportador *EntradaTransportador // grupo transporta; proibido com Modalidade "9" (845)
	Veiculo       *EntradaVeiculo       // veicTransp; proibido em operação interestadual (868)
	Reboques      []EntradaVeiculo      // até 5; mesma regra do veículo
	Volumes       []EntradaVolume
}

type EntradaTransportador struct {
	CNPJ string // CNPJ ou CPF, nunca os dois
	CPF  string
	Nome string
	IE   string // exige UF (559)
	End  string // endereço completo em uma linha (xEnder)
	Mun  string
	UF   string
}

type EntradaVeiculo struct {
	Placa string
	UF    string
	RNTC  string
}

type EntradaVolume struct {
	Quantidade int
	Especie    string
	Marca      string
	Numeracao  string
	PesoLiq    float64 // kg
	PesoBruto  float64 // kg
	Lacres     []string
}

type EntradaPagamento struct {
	Forma  string // "01"=dinheiro "15"=boleto "99"=outros
	XPag   string // obrigatório quando Forma="99" (descrição do meio de pagamento)
	Valor  float64
	APrazo bool

	// Grupo card: sempre para Forma "03" crédito, "04" débito e "17" PIX
	// (YA04-10, senão cStat 391); para 10, 11, 12, 13, 15 e 18 só se algum dos
	// campos abaixo vier preenchido; nunca nos demais (YA04-20). TpIntegra vazio assume "2" (não integrado): a maioria dos
	// emitentes não roda o pagamento pelo próprio sistema, só registra a
	// bandeira usada na maquininha de terceiro.
	TBand             string // 01=Visa, 02=Mastercard, 03=Amex, 06=Elo, 07=Hipercard... tabela oficial por código
	TpIntegra         string // "1"=integrado (TEF/POS do emissor) "2"=não integrado (padrão quando TBand preenchido)
	CNPJCredenciadora string
	CAut              string // código de autorização da transação, se disponível
}

// aparar normaliza toda string da entrada (ver normalizarTexto): o XSD da
// SEFAZ recusa texto com espaço nas pontas ou quebra de linha (cStat 225), e
// isso sempre vem de digitação ou cópia. Fica aqui, antes de validar e
// montar, pra cobrir campo novo sem ninguém lembrar de tratar.
func aparar(v reflect.Value) {
	switch v.Kind() {
	case reflect.String:
		if v.CanSet() {
			v.SetString(normalizarTexto(v.String()))
		}
	case reflect.Struct:
		for i := 0; i < v.NumField(); i++ {
			aparar(v.Field(i))
		}
	case reflect.Slice, reflect.Array:
		for i := 0; i < v.Len(); i++ {
			aparar(v.Index(i))
		}
	case reflect.Pointer:
		if !v.IsNil() {
			aparar(v.Elem())
		}
	}
}

// paisOuBrasil: país vazio saía como <cPais></cPais> (cStat 225). Endereço
// sem país informado é nacional — exportação sempre traz o país.
func paisOuBrasil(v, brasil string) string {
	if v == "" {
		return brasil
	}
	return v
}

// ── Build ─────────────────────────────────────────────────────────────────────

// Build converte uma EntradaNFe em []byte do XML pronto para assinar.
func Build(e EntradaNFe) ([]byte, ChaveAcesso, error) {
	aparar(reflect.ValueOf(&e).Elem())
	if err := validarEntrada(e); err != nil {
		return nil, ChaveAcesso{}, fmt.Errorf("builder: %w", err)
	}

	mod := e.Mod
	if mod == "" {
		mod = ModeloNFe
	}
	// tpEmis entra na própria chave de acesso (posição fixa, antes do cNF) —
	// tem que bater com o <tpEmis> do XML (montado abaixo com o mesmo
	// default). Antes disso era sempre "1" aqui, então qualquer emissão em
	// contingência (FS-DA, EPEC) saía com chave e elemento divergentes; a
	// SEFAZ valida essa consistência.
	tpEmisChave := e.TpEmis
	if tpEmisChave == "" {
		tpEmisChave = "1"
	}
	chave := NovaChave(e.Emitente.End.UF, FormatarCNPJ(e.Emitente.CNPJ),
		e.Serie, e.NNF, tpEmisChave, mod, e.DhEmi)

	nfe, err := montarNFe(e, chave)
	if err != nil {
		return nil, ChaveAcesso{}, fmt.Errorf("builder: %w", err)
	}

	data, err := xml.Marshal(nfe)
	if err != nil {
		return nil, ChaveAcesso{}, fmt.Errorf("builder: marshal: %w", err)
	}
	if err := conferirXML(data); err != nil {
		return nil, ChaveAcesso{}, fmt.Errorf("builder: %w", err)
	}

	// Adiciona declaração XML e garante sem espaços extras
	xmlBytes := []byte(xml.Header + string(data))
	return xmlBytes, chave, nil
}

// TotaisEPEC contém os 3 valores que o evento prévio EPEC exige (vNF, vICMS,
// vST) já formatados no padrão decimal do leiaute — mesmo cálculo usado no
// total da NF-e (montarDetalhes), exposto aqui pra quem monta o evento EPEC
// não duplicar a soma de impostos por item.
type TotaisEPEC struct {
	VNF   string
	VICMS string
	VST   string
}

// CalcularTotaisEPEC soma os itens de uma EntradaNFe pros 3 campos que o
// evento prévio EPEC exige. Não builda nem valida o resto da entrada — só a
// conta, reaproveitando a mesma lógica de imposto por item do Build normal.
func CalcularTotaisEPEC(e EntradaNFe) (TotaisEPEC, error) {
	_, totais, _, err := montarDetalhes(e)
	if err != nil {
		return TotaisEPEC{}, fmt.Errorf("builder: calcular totais EPEC: %w", err)
	}
	return TotaisEPEC{VNF: totais.VNF, VICMS: totais.VICMS, VST: totais.VST}, nil
}

// ── Montagem ─────────────────────────────────────────────────────────────────

func montarNFe(e EntradaNFe, chave ChaveAcesso) (NFe, error) {
	detalhes, totais, ibscbsTot, err := montarDetalhes(e)
	if err != nil {
		return NFe{}, err
	}

	// modelo e tipo de impressão
	mod := e.Mod
	if mod == "" {
		mod = ModeloNFe
	}
	tpImp := "1"
	if mod == ModeloNFCe {
		tpImp = "4"
	}

	// dest como ponteiro — NFC-e permite consumidor não identificado (dest nil)
	var dest *Destinatario
	if e.Dest.CNPJ != "" || e.Dest.CPF != "" || e.Dest.Nome != "" {
		d := montarDest(e.Dest)
		dest = &d
	}

	// idDest: 1=interna, 2=interestadual (só compara UFs quando há dest)
	idDest := "1"
	if e.Dest.End.UF != "" && e.Emitente.End.UF != e.Dest.End.UF {
		idDest = "2"
	}

	tpAmb := e.TpAmb
	if tpAmb == "" {
		tpAmb = "2" // default homologação
	}
	// Em homologação o xNome do destinatário tem que ser exatamente este texto
	// (regra nacional, todo SEFAZ). Sem isso a SEFAZ rejeita com cStat=999
	// "Erro não catalogado", que não dá nenhuma pista da causa.
	if tpAmb == "2" && dest != nil {
		dest.XNome = XNomeDestHomologacao
	}
	// Destinatário não contribuinte (indIEDest=9) só existe em operação com
	// consumidor final -- a SEFAZ recusa a outra combinação (cStat=696,
	// "Operação com não contribuinte deve indicar operação com consumidor
	// final"). Não é escolha do emitente, então o indFinal acompanha em vez
	// de virar rejeição.
	indFinal := e.IndFinal
	if (dest != nil && dest.IndIEDest == "9") || mod == ModeloNFCe {
		indFinal = "1" // NFC-e é sempre venda a consumidor final
	}
	finNFe := e.FinNFe
	if finNFe == "" {
		finNFe = "1"
	}

	tpNF := e.TpNF
	if tpNF == "" {
		tpNF = "1" // padrão: saída
	}

	tpEmis := e.TpEmis
	if tpEmis == "" {
		tpEmis = "1"
	}

	// modFrete não tem valor vazio válido no enum — sem default aqui, quem
	// esquecer de preencher só descobre com cStat=225 "Falha no Schema XML"
	// vindo da SEFAZ, que não diz qual campo.
	modFrete := e.Frete.Modalidade
	if modFrete == "" {
		modFrete = "9" // sem ocorrência de transporte
	}

	var nfref []NFref
	if e.ChaveNFeRef != "" {
		nfref = []NFref{{RefNFe: e.ChaveNFeRef}}
	}

	nfe := NFe{
		Xmlns: NsNFe,
		InfNFe: InfNFe{
			Versao: VersaoNFe,
			Id:     chave.ID(),
			Ide: Ide{
				CUF:         chave.CUF,
				CNF:         chave.CNF,
				NatOp:       e.NatOp,
				Mod:         mod,
				Serie:       semZerosEsquerda(chave.Serie),
				NNF:         semZerosEsquerda(chave.NNF),
				DhEmi:       e.DhEmi.Format("2006-01-02T15:04:05-07:00"),
				TpNF:        tpNF,
				IdDest:      idDest,
				CMunFG:      e.Emitente.End.CodigoMun,
				TpImp:       tpImp,
				TpEmis:      tpEmis,
				CDV:         chave.CDV,
				TpAmb:       tpAmb,
				FinNFe:      finNFe,
				TpNFDebito:  e.TpNFDebito,
				TpNFCredito: e.TpNFCredito,
				IndFinal:    indFinal,
				IndPres:     e.IndPres,
				ProcEmi:     "0",
				VerProc:     "nfe-go v0.1",
				DhCont:      e.DhCont,
				XJust:       e.XJust,
				NFref:       nfref,
			},
			Emit:   montarEmitente(e.Emitente),
			Dest:   dest,
			AutXML: montarAutXML(e.AutXML),
			Det:    detalhes,
			Total:  Total{VProdLiqTot: somarVProdLiq(detalhes), ICMSTot: totais, IBSCBSTot: ibscbsTot},
			Transp: montarTransporte(e.Frete, modFrete),
			Cobr:   montarCobranca(e.Cobranca),
			Pag:    montarPagamento(e.Pagamento),
			InfAdic: func() *InfAdic {
				if e.InfCpl == "" {
					return nil
				}
				return &InfAdic{InfCpl: e.InfCpl}
			}(),
			InfRespTec: func() *InfRespTec {
				if e.RespTecCNPJ == "" {
					return nil
				}
				return &InfRespTec{
					CNPJ:     e.RespTecCNPJ,
					XContato: e.RespTecContato,
					Email:    e.RespTecEmail,
					Fone:     e.RespTecFone,
				}
			}(),
		},
	}

	if err := fecharPagamento(&nfe.InfNFe.Pag, nfe.InfNFe.Total.ICMSTot.VNF, mod); err != nil {
		return NFe{}, err
	}

	// tpEmis=9 (contingência offline): o QR Code precisa do DigestValue da
	// assinatura, que só existe depois de assinar — montado por
	// MontarQRCodeContingenciaNFCe e injetado pós-assinatura.
	if mod == ModeloNFCe && tpEmis != "9" {
		nfe.InfNFeSupl = montarQRCode(e, chave, tpAmb)
	}

	return nfe, nil
}

// qrHashCode calcula o cHashQRCode: SHA-1 da string de parâmetros (já unida
// por "|", sem o hash) concatenada diretamente com o CSC. Resultado em hex
// maiúsculo (40 chars). Vale igual pro QR online e pro de contingência.
func qrHashCode(paramsUnidos, csc string) string {
	h := sha1.Sum([]byte(paramsUnidos + csc))
	return strings.ToUpper(hex.EncodeToString(h[:]))
}

// QRCodeOnlineV2 monta a URL do QR Code 2.00 da emissão ONLINE (manual v6.0,
// 4.3.1): URL?p=chNFe|2|tpAmb|idCSC|hash, com hash = SHA-1(params+CSC) em hex
// maiúsculo. idCSC vai sem zeros à esquerda.
func QRCodeOnlineV2(urlConsulta, chNFe, tpAmb, cscID, csc string) string {
	params := strings.Join([]string{chNFe, QRVersao2, tpAmb, semZerosEsquerda(cscID)}, "|")
	return urlConsulta + "?p=" + params + "|" + qrHashCode(params, csc)
}

// QRCodeOfflineV2 monta a URL do QR Code 2.00 da contingência OFFLINE (manual
// v6.0, 4.3.2/4.3.5): URL?p=chNFe|2|tpAmb|dd|vNF|digValHex|idCSC|hash.
//
// digValHex é o hex dos CARACTERES do DigestValue como aparecem no XML (o
// texto base64 de 28 bytes vira 56 dígitos hex) -- é o que o exemplo do manual
// mostra (yzGY... -> 797a4759...) e o que o campo "56*" da tabela 3 pede. Não
// é o hex dos 20 bytes decodificados.
func QRCodeOfflineV2(urlConsulta, chNFe, tpAmb, dia, vNF, digestValueB64, cscID, csc string) string {
	params := strings.Join([]string{
		chNFe, QRVersao2, tpAmb, dia, vNF,
		hex.EncodeToString([]byte(strings.TrimSpace(digestValueB64))),
		semZerosEsquerda(cscID),
	}, "|")
	return urlConsulta + "?p=" + params + "|" + qrHashCode(params, csc)
}

// QRCodeOnlineV3 monta a URL do QR Code 3.00 da emissão ONLINE (manual v6.0,
// 4.4.1): URL?p=chNFe|3|tpAmb. Sem CSC e sem hash.
func QRCodeOnlineV3(urlConsulta, chNFe, tpAmb string) string {
	return urlConsulta + "?p=" + strings.Join([]string{chNFe, QRVersao3, tpAmb}, "|")
}

// QRCodeOfflineV3 monta a URL do QR Code 3.00 da contingência OFFLINE (manual
// v6.0, 4.4.2): URL?p=chNFe|3|tpAmb|dd|vNF|tpId|id|assinatura, onde
// assinatura é RSA-SHA1 em Base64 dos parâmetros 1 a 7 (com os "|") feita com a
// chave do certificado que assina a NFC-e. tpId/id: 1=CNPJ, 2=CPF,
// 3=idEstrangeiro (id vazio); destinatário não identificado = ambos vazios.
func QRCodeOfflineV3(urlConsulta, chNFe, tpAmb, dia, vNF, tpID, id string, chave *rsa.PrivateKey) (string, error) {
	params := strings.Join([]string{chNFe, QRVersao3, tpAmb, dia, vNF, tpID, id}, "|")
	h := sha1.Sum([]byte(params))
	sig, err := rsa.SignPKCS1v15(rand.Reader, chave, crypto.SHA1, h[:])
	if err != nil {
		return "", fmt.Errorf("builder: assinar QR Code 3.00: %w", err)
	}
	return urlConsulta + "?p=" + params + "|" + base64.StdEncoding.EncodeToString(sig), nil
}

// qrDestinatario devolve o par tpId/id do QR Code 3.00 offline.
func qrDestinatario(d EntradaDest) (tp, id string) {
	switch {
	case d.CNPJ != "":
		return "1", onlyDigits(d.CNPJ)
	case d.CPF != "":
		return "2", onlyDigits(d.CPF)
	}
	return "", ""
}

func onlyDigits(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// montarQRCode gera o infNFeSupl da NFC-e emitida ONLINE (tpEmis != 9) na
// versão pedida em e.QRVersao (2 = padrão, 3).
//
// O QR de contingência offline (tpEmis=9) é outro formato -- precisa do
// DigestValue (v2) ou da chave do certificado (v3), só disponíveis na hora de
// assinar (ver MontarQRCodeContingenciaNFCe / ...V3).
func montarQRCode(e EntradaNFe, chave ChaveAcesso, tpAmb string) *InfNFeSupl {
	chNFe := chave.String()
	var qrCode string
	if e.QRVersao == QRVersao3 {
		qrCode = QRCodeOnlineV3(e.UrlConsultaNFCe, chNFe, tpAmb)
	} else {
		qrCode = QRCodeOnlineV2(e.UrlConsultaNFCe, chNFe, tpAmb, e.CSCId, e.CSC)
	}
	// urlChave é só a URL base da consulta por chave (o schema limita a 85
	// chars — a URL de GO + "?chNFe=" + 44 dígitos estoura). O consumidor
	// digita a chave nesse site; quem já tem o QR não usa esse campo.
	return &InfNFeSupl{QrCode: qrCode, UrlChave: e.urlChave()}
}

// urlChave devolve a URL da tag <urlChave>: UrlChaveNFCe se preenchida, senão
// UrlConsultaNFCe (comportamento anterior à v1.19.6).
func (e EntradaNFe) urlChave() string {
	if e.UrlChaveNFCe != "" {
		return e.UrlChaveNFCe
	}
	return e.UrlConsultaNFCe
}

// MontarQRCodeContingenciaNFCe monta o infNFeSupl da NFC-e em contingência
// offline (tpEmis=9) com QR Code 2.00. Precisa do DigestValue da assinatura
// (base64, como sai no <DigestValue> do XML assinado) e do valor total da nota
// (vNF, 2 casas, ponto decimal -- o mesmo de <ICMSTot><vNF>). Ver
// QRCodeOfflineV2 para o formato.
func MontarQRCodeContingenciaNFCe(e EntradaNFe, chave ChaveAcesso, vNF, digestValueB64 string) (*InfNFeSupl, error) {
	if _, err := base64.StdEncoding.DecodeString(strings.TrimSpace(digestValueB64)); err != nil {
		return nil, fmt.Errorf("builder: DigestValue base64 inválido: %w", err)
	}
	tpAmb := e.TpAmb
	if tpAmb == "" {
		tpAmb = "2"
	}
	qrCode := QRCodeOfflineV2(e.UrlConsultaNFCe, chave.String(), tpAmb, e.DhEmi.Format("02"), vNF, digestValueB64, e.CSCId, e.CSC)
	return &InfNFeSupl{QrCode: qrCode, UrlChave: e.urlChave()}, nil
}

// MontarQRCodeContingenciaNFCeV3 é a versão 3.00 da contingência offline:
// assina os parâmetros com a chave do certificado (sem CSC).
func MontarQRCodeContingenciaNFCeV3(e EntradaNFe, chave ChaveAcesso, vNF string, chavePriv *rsa.PrivateKey) (*InfNFeSupl, error) {
	tpAmb := e.TpAmb
	if tpAmb == "" {
		tpAmb = "2"
	}
	tp, id := qrDestinatario(e.Dest)
	qrCode, err := QRCodeOfflineV3(e.UrlConsultaNFCe, chave.String(), tpAmb, e.DhEmi.Format("02"), vNF, tp, id, chavePriv)
	if err != nil {
		return nil, err
	}
	return &InfNFeSupl{QrCode: qrCode, UrlChave: e.urlChave()}, nil
}

// XMLFragment serializa o infNFeSupl com o nome de tag do schema (minúsculo).
// Usado pra injetar o bloco depois da assinatura (contingência) — encoding/xml
// sozinho usaria o nome do tipo Go ("InfNFeSupl").
func (s *InfNFeSupl) XMLFragment() string {
	esc := func(v string) string {
		var b strings.Builder
		_ = xml.EscapeText(&b, []byte(v))
		return b.String()
	}
	return "<infNFeSupl><qrCode>" + esc(s.QrCode) + "</qrCode><urlChave>" + esc(s.UrlChave) + "</urlChave></infNFeSupl>"
}

func montarEmitente(e EntradaEmitente) Emitente {
	return Emitente{
		CNPJ:           FormatarCNPJ(e.CNPJ),
		XNome:          e.Nome,
		XFant:          e.Fantasia,
		IE:             FormatarIE(e.IE),
		CRT:            e.CRT,
		TpRegimeIBSCBS: e.TpRegimeIBSCBS,
		EnderEmit: EnderecoEmit{
			XLgr:    e.End.Logradouro,
			Nro:     e.End.Numero,
			XCpl:    e.End.Complemento,
			XBairro: e.End.Bairro,
			CMun:    e.End.CodigoMun,
			XMun:    e.End.Municipio,
			UF:      e.End.UF,
			CEP:     FormatarCEP(e.End.CEP),
			CPais:   paisOuBrasil(e.End.Pais, "1058"),
			XPais:   paisOuBrasil(e.End.NomePais, "Brasil"),
			Fone:    e.End.Fone,
		},
	}
}

func montarDest(d EntradaDest) Destinatario {
	// indIEDest não tem valor vazio válido no enum. "9" (não contribuinte) é o
	// caso comum de destinatário sem inscrição estadual informada.
	indIEDest := d.IndIEDest
	if indIEDest == "" {
		indIEDest = "9"
	}
	ie := FormatarIE(d.IE)
	// O leiaute atual não aceita o literal ISENTO na tag IE. Para não
	// contribuinte/isento, a ausência da tag é a representação correta. Se o
	// operador digitou ISENTO, também traduzimos a classificação para 2.
	if strings.EqualFold(ie, "ISENTO") {
		ie = ""
		indIEDest = "2"
	}

	dest := Destinatario{
		CNPJ:      FormatarCNPJ(d.CNPJ),
		CPF:       FormatarCPF(d.CPF),
		XNome:     d.Nome,
		IndIEDest: indIEDest,
		IE:        ie,
		Email:     d.Email,
	}

	// Sem UF não dá pra montar um enderDest válido — melhor omitir o grupo
	// inteiro (é minOccurs=0) do que emitir com filhos obrigatórios vazios.
	if d.End.UF != "" {
		dest.EnderDest = &EnderecoDest{
			XLgr:    d.End.Logradouro,
			Nro:     d.End.Numero,
			XCpl:    d.End.Complemento,
			XBairro: d.End.Bairro,
			CMun:    d.End.CodigoMun,
			XMun:    d.End.Municipio,
			UF:      d.End.UF,
			CEP:     FormatarCEP(d.End.CEP),
			CPais:   paisOuBrasil(d.End.Pais, "1058"),
			XPais:   paisOuBrasil(d.End.NomePais, "Brasil"),
			Fone:    d.End.Fone,
		}
	}
	return dest
}

func montarAutXML(entradas []EntradaAutXML) []AutXML {
	if len(entradas) == 0 {
		return nil
	}
	autXML := make([]AutXML, len(entradas))
	for i, a := range entradas {
		autXML[i] = AutXML{CNPJ: FormatarCNPJ(a.CNPJ), CPF: FormatarCPF(a.CPF)}
	}
	return autXML
}

func montarDetalhes(e EntradaNFe) ([]Detalhe, ICMSTot, *IBSCBSTot, error) {
	var detalhes []Detalhe
	tot := ICMSTot{}
	rateioFrete, rateioSeg, rateioOutro := ratearFrete(e)
	vProdTotal := 0.0
	vDescTotal := 0.0
	vBCTotal := 0.0
	vICMSTotal := 0.0
	vICMSDesonTotal := 0.0
	vBCSTTotal := 0.0
	vICMSSTTotal := 0.0
	vPISTotal := 0.0
	vCOFINSTotal := 0.0
	vBCIBSCBSTotal := 0.0
	vIBSUFTotal := 0.0
	vIBSMunTotal := 0.0
	vIBSTotal := 0.0
	vCBSTotal := 0.0
	vIPITotal := 0.0
	vICMSUFDestTotal := 0.0
	vICMSUFRemetTotal := 0.0
	vFCPUFDestTotal := 0.0
	vTotTribTotal := 0.0
	temIBSCBS := false
	temSN := false // algum item com gTribSN (NT 2026.005)
	vIBSSNTotal, vCBSSNTotal := 0.0, 0.0
	temDIFAL := false

	for i, item := range e.Itens {
		vProd := item.Quantidade * item.VUnitario
		vProdTotal += vProd
		vDescTotal += item.VDesconto

		imp, totItem, err := montarImposto(item, e.Emitente.CRT, e.Emitente.TpRegimeIBSCBS, rateioFrete[i], rateioSeg[i], rateioOutro[i])
		if err != nil {
			return nil, ICMSTot{}, nil, err
		}
		if item.VTotTrib < 0 {
			return nil, ICMSTot{}, nil, fmt.Errorf("builder: vTotTrib negativo (item %q)", item.CProd)
		}
		imp.VTotTrib = fmtValOmitZero(arred2(item.VTotTrib))
		vTotTribTotal += arred2(item.VTotTrib)
		vBCTotal += totItem.vBC
		vICMSTotal += totItem.vICMS
		vICMSDesonTotal += totItem.vICMSDeson
		vBCSTTotal += totItem.vBCST
		vICMSSTTotal += totItem.vICMSST
		vPISTotal += totItem.vPIS
		vCOFINSTotal += totItem.vCOFINS
		vIPITotal += totItem.vIPI
		vICMSUFDestTotal += totItem.vICMSUFDest
		vICMSUFRemetTotal += totItem.vICMSUFRemet
		vFCPUFDestTotal += totItem.vFCPUFDest
		temDIFAL = temDIFAL || item.ICMSUFDest != nil
		if totItem.temGTribSN {
			temSN = true
			vIBSSNTotal += totItem.vIBSSN
			vCBSSNTotal += totItem.vCBSSN
		}
		if totItem.temGIBSCBS {
			temIBSCBS = true
			vBCIBSCBSTotal += totItem.vBCIBSCBS
			vIBSUFTotal += totItem.vIBSUF
			vIBSMunTotal += totItem.vIBSMun
			vIBSTotal += totItem.vIBS
			vCBSTotal += totItem.vCBS
		}

		// Em homologação a descrição do PRIMEIRO item tem que ser exatamente
		// este texto (regra nacional, MOC) — senão cStat=373. Igual ao
		// tratamento do xNome do destinatário (ver montarNFe).
		xProd := item.Nome
		if i == 0 && e.TpAmb != "1" {
			xProd = XProdPrimeiroItemHomologacao
		}

		det := Detalhe{
			NItem: fmt.Sprintf("%d", i+1),
			Prod: Produto{
				CProd:    item.CProd,
				CEAN:     ceanOuSemGTIN(item.CEAN),
				XProd:    xProd,
				NCM:      item.NCM,
				CEST:     FormatarCEP(item.CEST), // só dígitos: " 28.004.80" colado dava 225
				CBenef:   item.CBenef,
				CFOP:     item.CFOP,
				UCom:     item.Unidade,
				QCom:     fmtQtd(item.Quantidade),
				VUnCom:   fmtVal(item.VUnitario),
				VProd:    fmtVal(vProd),
				CEANTrib: ceanOuSemGTIN(item.CEAN),
				UTrib:    item.Unidade,
				QTrib:    fmtQtd(item.Quantidade),
				VUnTrib:  fmtVal(item.VUnitario),
				VDesc:    fmtValOmitZero(item.VDesconto),
				IndTot:   "1",
				CAtivSN:  item.CAtivSN,
			},
			Imposto: imp,
		}

		if gerarValorLiquido(e) {
			// Até 2026 vProd não contém IBS/CBS/IS: líquido = bruto (NT 2026.008).
			det.Prod.VUnComLiq = det.Prod.VUnCom
			det.Prod.VProdLiq = det.Prod.VProd
		}
		if e.Frete.VFrete > 0 {
			det.Prod.VFrete = fmtVal(float64(rateioFrete[i]) / 100)
		}
		if e.Frete.VSeg > 0 {
			det.Prod.VSeg = fmtVal(float64(rateioSeg[i]) / 100)
		}
		if e.Frete.VOutro > 0 {
			det.Prod.VOutro = fmtVal(float64(rateioOutro[i]) / 100)
		}

		detalhes = append(detalhes, det)
	}

	if vDescTotal > 0 {
		tot.VDesc = fmtVal(vDescTotal)
	}
	tot.VProd = fmtVal(vProdTotal)
	tot.VFrete = fmtVal(e.Frete.VFrete)
	// vST compõe o valor total da operação (MOC 4.00, vNF); omitir esse
	// valor gera rejeição 610 quando há ST prospectivo, como CSOSN 201/202.
	// W16-10: vNF = vProd - vDesc + vST + vFrete + vSeg + vOutro.
	tot.VNF = fmtVal(vProdTotal + e.Frete.VFrete + e.Frete.VSeg + e.Frete.VOutro + vICMSSTTotal - vDescTotal)
	tot.VBC = fmtVal(vBCTotal)
	tot.VICMS = fmtVal(vICMSTotal)
	tot.VICMSDeson = fmtVal(vICMSDesonTotal) // indDeduzDeson=0: não sai do vNF
	tot.VFCPUFDest = fmtValOmitZero(vFCPUFDestTotal)
	tot.VICMSUFDest = fmtValOmitZero(vICMSUFDestTotal)
	tot.VICMSUFRemet = fmtValOmitZero(vICMSUFRemetTotal)
	if temDIFAL {
		tot.VICMSUFDest = fmtVal(vICMSUFDestTotal)
		tot.VICMSUFRemet = fmtVal(vICMSUFRemetTotal) // zero desde 2019, mas presente
	}
	tot.VFCP = "0.00"
	tot.VBCST = fmtVal(vBCSTTotal)
	tot.VST = fmtVal(vICMSSTTotal)
	tot.VFCPST = "0.00"
	tot.VFCPSTRet = "0.00"
	tot.VSeg = fmtVal(e.Frete.VSeg)
	tot.VII = "0.00"
	tot.VIPI = fmtVal(vIPITotal)
	tot.VIPIDevol = "0.00"
	tot.VPIS = fmtVal(vPISTotal)
	tot.VCOFINS = fmtVal(vCOFINSTotal)
	tot.VOutro = fmtVal(e.Frete.VOutro)
	tot.VTotTrib = fmtVal(vTotTribTotal)
	if tot.VDesc == "" {
		tot.VDesc = "0.00"
	}

	var ibscbsTot *IBSCBSTot
	if temIBSCBS || temSN {
		// vBCIBSCBS é obrigatório no schema (TIBSCBSMonoTot); gIBS/gCBS são
		// opcionais e saem só quando algum item tem gIBSCBS.
		ibscbsTot = &IBSCBSTot{VBCIBSCBS: fmtVal(vBCIBSCBSTotal)}
		if temIBSCBS {
			ibscbsTot.GIBS = &GIBSTotal{
				GIBSUF:           GIBSUFTotal{VDif: "0.00", VDevTrib: "0.00", VIBSUF: fmtVal(vIBSUFTotal)},
				GIBSMun:          GIBSMunTotal{VDif: "0.00", VDevTrib: "0.00", VIBSMun: fmtVal(vIBSMunTotal)},
				VIBS:             fmtVal(vIBSTotal),
				VCredPres:        "0.00",
				VCredPresCondSus: "0.00",
			}
			ibscbsTot.GCBS = &GCBSTotalIBS{
				VDif: "0.00", VDevTrib: "0.00", VCBS: fmtVal(vCBSTotal),
				VCredPres: "0.00", VCredPresCondSus: "0.00",
			}
		}
		if temSN {
			ibscbsTot.GTribSN = &GTribSNTotal{VIBSSN: fmtVal(vIBSSNTotal), VCBSSN: fmtVal(vCBSSNTotal)}
		}
	}

	return detalhes, tot, ibscbsTot, nil
}

// cstPISNaoTributado são os únicos CST que o schema 4.00 aceita dentro de
// PISNT/COFINSNT. Qualquer outro fora de 01/02/03 é "outras operações" e vai
// em PISOutr/COFINSOutr — CST 49 (o usual do Simples) dentro de PISNT faz a
// SEFAZ recusar o lote inteiro com cStat 225, "Falha no Schema XML".
var cstPISNaoTributado = map[string]bool{"04": true, "05": true, "06": true, "07": true, "08": true, "09": true}

// cstPISValido é a tabela de CST de PIS/COFINS que o builder sabe montar.
// Fora dela o XML sai com cStat 225 sem nome de campo ("0" digitado derrubou
// notas reais). 03 (alíquota por quantidade, PISQtde) não é montado.
var cstPISValido = func() map[string]bool {
	m := map[string]bool{"01": true, "02": true, "49": true, "98": true, "99": true}
	for c := range cstPISNaoTributado {
		m[c] = true
	}
	for _, faixa := range [][2]int{{50, 56}, {60, 67}, {70, 75}} {
		for n := faixa[0]; n <= faixa[1]; n++ {
			m[fmt.Sprint(n)] = true
		}
	}
	return m
}()

// montarPISCOFINS resolve PIS/COFINS do item. CST vazio aplica defaultCST
// (comportamento de antes desse override existir: "07" isento pro Simples,
// "01"@0.65/3.00 pro Regime Normal). CSTs 01/02 levam vBC+alíquota; 04-09 são
// não-tributação (sem base nem valor); o resto vai em "outras operações",
// onde vBC e alíquota são obrigatórios pelo schema — zerados quando não há
// tributo, que é o caso do Simples com CST 49.
func montarPISCOFINS(p EntradaPISCofins, vProd float64, defaultCST string) (*PIS, *COFINS, float64, float64, error) {
	if p.Omitir {
		return nil, nil, 0, 0, nil
	}
	cst, aliqPIS, aliqCOFINS := p.CST, p.AliqPIS, p.AliqCOFINS
	if cst == "" {
		cst = defaultCST
		if cst == "01" {
			aliqPIS, aliqCOFINS = 0.65, 3.00
		}
	}
	// "1" digitado no lugar de "01" só tem uma leitura: completa o zero.
	if len(cst) == 1 {
		cst = "0" + cst
	}
	if !cstPISValido[cst] {
		return nil, nil, 0, 0, fmt.Errorf("CST de PIS/COFINS inválido (%q): use um código de 2 dígitos da tabela (ex.: 01 tributado, 07 isento, 49 Simples Nacional)", p.CST)
	}

	switch cst {
	case "01", "02":
		vPIS := vProd * aliqPIS / 100
		vCOFINS := vProd * aliqCOFINS / 100
		return &PIS{PISAliq: &PISAliq{CST: cst, VBC: fmtVal(vProd), PPIS: fmtVal(aliqPIS), VPIS: fmtVal(vPIS)}},
			&COFINS{COFINSAliq: &COFINSAliq{CST: cst, VBC: fmtVal(vProd), PCOFINS: fmtVal(aliqCOFINS), VCOFINS: fmtVal(vCOFINS)}},
			vPIS, vCOFINS, nil
	default:
		if cstPISNaoTributado[cst] {
			return &PIS{PISNt: &PISNt{CST: cst}}, &COFINS{COFINSNt: &COFINSNt{CST: cst}}, 0, 0, nil
		}
		// Outras operações (49, 50-56, 60-67, 70-75, 98, 99...): o grupo exige
		// vBC e alíquota. Sem alíquota informada sai tudo zero, que é como o
		// Simples Nacional declara PIS/COFINS na NFC-e.
		vBC := vProd
		if p.ZerarBC {
			aliqPIS, aliqCOFINS = 0, 0
		}
		if aliqPIS == 0 && aliqCOFINS == 0 {
			vBC = 0
		}
		vPIS := vBC * aliqPIS / 100
		vCOFINS := vBC * aliqCOFINS / 100
		return &PIS{PISOutr: &PISOutr{CST: cst, VBC: fmtVal(vBC), PPIS: fmtVal(aliqPIS), VPIS: fmtVal(vPIS)}},
			&COFINS{COFINSOutr: &COFINSOutr{CST: cst, VBC: fmtVal(vBC), PCOFINS: fmtVal(aliqCOFINS), VCOFINS: fmtVal(vCOFINS)}},
			vPIS, vCOFINS, nil
	}
}

// totaisItem carrega as parcelas de ICMS e IBS/CBS de um item que precisam
// ser somadas no total da NF-e -- SEFAZ rejeita (regras 531/etc.) se o total
// declarado não bater com o somatório dos itens.
type totaisItem struct {
	vBC, vICMS, vBCST, vICMSST             float64
	vICMSDeson                             float64
	vPIS, vCOFINS                          float64
	vIPI                                   float64
	vBCIBSCBS, vIBSUF, vIBSMun, vIBS, vCBS float64
	vICMSUFDest, vICMSUFRemet, vFCPUFDest  float64
	// NT 2026.005: gIBSCBS emitido? gTribSN emitido (e valores)?
	temGIBSCBS, temGTribSN bool
	vIBSSN, vCBSSN         float64
}

func montarImposto(item EntradaItem, crt, tpRegime string, vFrete, vSeg, vOutro int64) (Imposto, totaisItem, error) {
	imp, tot, err := montarImpostoTrib(item, crt, vFrete, vSeg, vOutro)
	if err != nil {
		return imp, tot, err
	}
	return imp, tot, aplicarIBSCBS(item, crt, tpRegime, vFrete, vSeg, vOutro, &imp, &tot)
}

func montarImpostoTrib(item EntradaItem, crt string, vFrete, vSeg, vOutro int64) (Imposto, totaisItem, error) {
	imp := Imposto{}

	icms := &ICMS{}
	orig := strings.TrimSpace(item.ICMS.Orig)
	cst := item.ICMS.CST
	if len(cst) == 3 && cst[0] >= '0' && cst[0] <= '8' && crt != "1" && crt != "2" && crt != "4" {
		// "200" = origem 2 + CST 00 (formato de tabela de contador / DANFE)
		if orig == "" {
			orig = cst[:1]
		}
		cst = cst[1:]
	}
	if orig == "" {
		orig = "0"
	}
	if len(orig) != 1 || orig[0] < '0' || orig[0] > '8' {
		return Imposto{}, totaisItem{}, fmt.Errorf("builder: origem da mercadoria %q inválida (item %q) — use 0 a 8", item.ICMS.Orig, item.CProd)
	}
	// Simples Nacional (CRT 1, 2 ou 4 MEI — o MEI usa CSOSN)
	if crt == "1" || crt == "2" || crt == "4" {
		csosn := item.ICMS.CSOSN
		if csosn == "" {
			csosn = "400" // isento/sem destaque (mais comum no SN)
		}
		vProd := item.Quantidade * item.VUnitario
		tot := totaisItem{}
		// Cada faixa de CSOSN tem grupo próprio no schema 4.00 -- o
		// ICMSSN102 só aceita 102/103/300/400 (enumeração fechada), então
		// jogar qualquer CSOSN nele derruba a nota com cStat=225 ("Falha no
		// Schema XML"), sem dizer qual campo.
		switch csosn {
		case "101":
			// 101 = permite crédito de ICMS ao destinatário. pCredSN é a
			// alíquota de crédito do Simples (Anexo I/II da LC 123) --
			// reusa EntradaICMS.Aliq, que no Simples não tem outro uso.
			// Sem alíquota o crédito sai 0,00: quem não transfere crédito
			// emite com CSOSN 102, não 101 zerado.
			if item.ICMS.Aliq <= 0 {
				return Imposto{}, totaisItem{}, fmt.Errorf("builder: CSOSN 101 exige a alíquota de crédito do Simples em ICMS.Aliq (item %q)", item.CProd)
			}
			icms.ICMSSN101 = &ICMSSN101{
				Orig: orig, CSOSN: "101",
				PCredSN:     fmtVal(item.ICMS.Aliq),
				VCredICMSSN: fmtVal(vProd * item.ICMS.Aliq / 100),
			}
		case "102", "103", "300", "400":
			icms.ICMSSN102 = &ICMSSN102{Orig: orig, CSOSN: csosn}
		case "201", "202":
			if item.ICMS.AliqST <= 0 {
				return Imposto{}, totaisItem{}, fmt.Errorf("builder: CSOSN %s exige a alíquota ST em ICMS.AliqST (item %q)", csosn, item.CProd)
			}
			// shortcut: o ICMS-ST do Simples não deduz o ICMS próprio (que seria
			// calculado pela alíquota normal, LC 123 art. 13 §1º XIII "a");
			// falta um campo de alíquota de dedução. Sai a maior — corrigir
			// quando houver cliente de SN substituto.
			st, err := calcularST(item, vProd, 0)
			if err != nil {
				return Imposto{}, totaisItem{}, err
			}
			modBCST, vBCST, vICMSST := st.mod, st.vBC, st.vICMS
			if csosn == "201" {
				if item.ICMS.Aliq <= 0 {
					return Imposto{}, totaisItem{}, fmt.Errorf("builder: CSOSN 201 exige a alíquota de crédito em ICMS.Aliq (item %q)", item.CProd)
				}
				icms.ICMSSN201 = &ICMSSN201{
					Orig: orig, CSOSN: csosn, ModBCST: modBCST,
					PMVAST: st.pMVA, PRedBCST: st.pRed, VBCST: fmtVal(vBCST),
					PICMSST: fmtVal(item.ICMS.AliqST), VICMSST: fmtVal(vICMSST),
					PCredSN: fmtVal(item.ICMS.Aliq), VCredICMSSN: fmtVal(vProd * item.ICMS.Aliq / 100),
				}
				tot.vBCST, tot.vICMSST = vBCST, vICMSST
			} else {
				icms.ICMSSN202 = &ICMSSN202{
					Orig: orig, CSOSN: csosn, ModBCST: modBCST,
					PMVAST: st.pMVA, PRedBCST: st.pRed, VBCST: fmtVal(vBCST),
					PICMSST: fmtVal(item.ICMS.AliqST), VICMSST: fmtVal(vICMSST),
				}
				tot.vBCST, tot.vICMSST = vBCST, vICMSST
			}
		case "500":
			// ICMS-ST retido na operação anterior (revenda de mercadoria já
			// tributada -- bebida, autopeça, etc). Valores vêm da nota de
			// entrada do fornecedor.
			icms.ICMSSN500 = &ICMSSN500{
				Orig: orig, CSOSN: "500",
				VBCSTRet:   fmtVal(item.ICMS.VBCSTRet),
				PST:        fmtVal(item.ICMS.PST),
				VICMSSTRet: fmtVal(item.ICMS.VICMSSTRet),
			}
		default:
			// 203/900 exigem grupos com ST e/ou ICMS próprio (os
			// tipos existem em tipos.go) e ainda não são montados aqui.
			// Erro explícito em vez de XML inválido: cStat=225 não diz nada.
			return Imposto{}, totaisItem{}, fmt.Errorf("builder: CSOSN %q ainda não suportado (item %q)", csosn, item.CProd)
		}
		imp.ICMS = icms
		pis, cofins, vPIS, vCOFINS, err := montarPISCOFINS(item.PISCofins, vProd, "07")
		if err != nil {
			return Imposto{}, totaisItem{}, fmt.Errorf("builder: item %q: %w", item.CProd, err)
		}
		imp.PIS, imp.COFINS = pis, cofins
		tot.vPIS, tot.vCOFINS = vPIS, vCOFINS
		return imp, tot, nil
	}

	// Regime Normal (CRT 3)
	if cst == "" {
		cst = "00"
	}
	if len(cst) == 1 { // "0" digitado no lugar de "00": leitura única
		cst = "0" + cst
	}
	vProd := item.Quantidade * item.VUnitario
	tot := totaisItem{}

	if (cst == "30" || cst == "70") && item.ICMS.AliqST <= 0 {
		return Imposto{}, totaisItem{}, fmt.Errorf("builder: CST %s exige a alíquota ST em ICMS.AliqST (item %q)", cst, item.CProd)
	}
	switch cst {
	case "00":
		vBC := vProd
		vICMS := vBC * item.ICMS.Aliq / 100
		icms.ICMS00 = &ICMS00{
			Orig: orig, CST: "00", ModBC: "3",
			VBC: fmtVal(vBC), PICMS: fmtVal(item.ICMS.Aliq), VICMS: fmtVal(vICMS),
		}
		tot.vBC, tot.vICMS = vBC, vICMS
	case "10":
		vBC := vProd
		vICMS := vBC * item.ICMS.Aliq / 100
		st, err := calcularST(item, vProd, vICMS)
		if err != nil {
			return Imposto{}, totaisItem{}, err
		}
		icms.ICMS10 = &ICMS10{
			Orig: orig, CST: "10", ModBC: "3",
			VBC: fmtVal(vBC), PICMS: fmtVal(item.ICMS.Aliq), VICMS: fmtVal(vICMS),
			ModBCST: st.mod, PMVAST: st.pMVA, PRedBCST: st.pRed,
			VBCST: fmtVal(st.vBC), PICMSST: fmtVal(item.ICMS.AliqST), VICMSST: fmtVal(st.vICMS),
		}
		tot.vBC, tot.vICMS, tot.vBCST, tot.vICMSST = vBC, vICMS, st.vBC, st.vICMS
	case "30":
		// Operação própria isenta/não tributada: o ST deduz o ICMS que seria
		// devido na operação própria (vProd × Aliq), quando informado.
		st, err := calcularST(item, vProd, vProd*item.ICMS.Aliq/100)
		if err != nil {
			return Imposto{}, totaisItem{}, err
		}
		icms.ICMS30 = &ICMS30{
			Orig: orig, CST: "30", ModBCST: st.mod, PMVAST: st.pMVA, PRedBCST: st.pRed,
			VBCST: fmtVal(st.vBC), PICMSST: fmtVal(item.ICMS.AliqST), VICMSST: fmtVal(st.vICMS),
		}
		tot.vBCST, tot.vICMSST = st.vBC, st.vICMS
	case "51":
		// pDif 0 seria ICMS cheio com CST de diferimento: quem não difere usa CST 00/20.
		if item.ICMS.PDif <= 0 || item.ICMS.PDif > 100 {
			return Imposto{}, totaisItem{}, fmt.Errorf("builder: CST 51 exige o percentual de diferimento em ICMS.PDif, de 0,01 a 100 (item %q, veio %.2f)", item.CProd, item.ICMS.PDif)
		}
		// Valores em cadeia já arredondados: as regras 351/352/353 comparam
		// os campos impressos entre si.
		vBC := arred2(vProd * (1 - item.ICMS.PRedBC/100))
		vICMSOp := arred2(vBC * item.ICMS.Aliq / 100)
		vICMSDif := arred2(vICMSOp * item.ICMS.PDif / 100)
		vICMS := arred2(vICMSOp - vICMSDif)
		icms.ICMS51 = &ICMS51{
			Orig: orig, CST: "51", ModBC: "3", PRedBC: fmtVal(item.ICMS.PRedBC), VBC: fmtVal(vBC),
			PICMS: fmtVal(item.ICMS.Aliq), VICMSOp: fmtVal(vICMSOp), PDif: fmtVal(item.ICMS.PDif),
			VICMSDif: fmtVal(vICMSDif), VICMS: fmtVal(vICMS),
		}
		tot.vBC, tot.vICMS = vBC, vICMS
	case "70":
		if item.ICMS.PRedBC <= 0 {
			return Imposto{}, totaisItem{}, fmt.Errorf("builder: CST 70 exige o percentual de redução da BC em ICMS.PRedBC (item %q)", item.CProd)
		}
		vBC := vProd * (1 - item.ICMS.PRedBC/100)
		vICMS := vBC * item.ICMS.Aliq / 100
		st, err := calcularST(item, vProd, vICMS)
		if err != nil {
			return Imposto{}, totaisItem{}, err
		}
		icms.ICMS70 = &ICMS70{
			Orig: orig, CST: "70", ModBC: "3", PRedBC: fmtVal(item.ICMS.PRedBC),
			VBC: fmtVal(vBC), PICMS: fmtVal(item.ICMS.Aliq), VICMS: fmtVal(vICMS),
			ModBCST: st.mod, PMVAST: st.pMVA, PRedBCST: st.pRed,
			VBCST: fmtVal(st.vBC), PICMSST: fmtVal(item.ICMS.AliqST), VICMSST: fmtVal(st.vICMS),
		}
		tot.vBC, tot.vICMS, tot.vBCST, tot.vICMSST = vBC, vICMS, st.vBC, st.vICMS
	case "40", "41", "50":
		icms.ICMS40 = &ICMS40{Orig: orig, CST: cst}
		if d := math.Round(item.ICMS.VICMSDeson*100) / 100; d > 0 {
			if item.ICMS.MotDesICMS == "" {
				return Imposto{}, totaisItem{}, fmt.Errorf("item %s: vICMSDeson exige motDesICMS", item.CProd)
			}
			icms.ICMS40.VICMSDeson, icms.ICMS40.MotDesICMS, icms.ICMS40.IndDeduzDeson = fmtVal(d), item.ICMS.MotDesICMS, "0"
			tot.vICMSDeson = d
		}
	case "60":
		icms.ICMS60 = &ICMS60{
			Orig:       orig,
			CST:        "60",
			VBCSTRet:   fmtVal(item.ICMS.VBCSTRet),
			PST:        fmtVal(item.ICMS.PST),
			VICMSSTRet: fmtVal(item.ICMS.VICMSSTRet),
		}
	case "20":
		vBC := vProd * (1 - item.ICMS.PRedBC/100)
		vICMS := vBC * item.ICMS.Aliq / 100
		icms.ICMS20 = &ICMS20{
			Orig: orig, CST: "20", ModBC: "3",
			PRedBC: fmtVal(item.ICMS.PRedBC), VBC: fmtVal(vBC),
			PICMS: fmtVal(item.ICMS.Aliq), VICMS: fmtVal(vICMS),
		}
		tot.vBC, tot.vICMS = vBC, vICMS
	default:
		// Antes caía em ICMS40 calado: CST 90 ou 51 saía como 40 (imposto
		// errado na nota autorizada). Recusar é o único caminho seguro.
		return Imposto{}, totaisItem{}, fmt.Errorf("builder: CST de ICMS %q não suportado (item %q) — use 00, 10, 20, 30, 40, 41, 50, 51, 60 ou 70", item.ICMS.CST, item.CProd)
	}

	imp.ICMS = icms
	pis, cofins, vPIS, vCOFINS, err := montarPISCOFINS(item.PISCofins, vProd, "01")
	if err != nil {
		return Imposto{}, totaisItem{}, fmt.Errorf("builder: item %q: %w", item.CProd, err)
	}
	imp.PIS, imp.COFINS = pis, cofins
	tot.vPIS, tot.vCOFINS = vPIS, vCOFINS

	if item.IPI != nil {
		vIPI := vProd * item.IPI.Aliq / 100
		// cEnq é obrigatório no schema; vazio vira 999 ("tributação normal /
		// outros", tabela de enquadramento) em vez de cStat 225.
		cEnq := strings.TrimSpace(item.IPI.CEnq)
		if cEnq == "" {
			cEnq = "999"
		}
		imp.IPI = &IPI{
			CEnq:    cEnq,
			IPITrib: &IPITrib{CST: item.IPI.CST, VBC: fmtVal(vProd), PIPI: fmtVal(item.IPI.Aliq), VIPI: fmtVal(vIPI)},
		}
		tot.vIPI = vIPI
	}

	if item.ICMSUFDest != nil {
		ud := item.ICMSUFDest
		vBCUFDest := vProd
		// Partilha 100% pro destino desde 2019: a parte da UF de origem é zero
		// (MOC NA15). Calcular pICMSInter aqui dava cStat 816.
		vICMSUFRemet := 0.0
		vICMSUFDest := vBCUFDest * (ud.AliqInterna - ud.AliqInterestadual) / 100 // pICMSInterPart=100% desde 2019
		if vICMSUFDest < 0 {
			vICMSUFDest = 0
		}
		vFCPUFDest := vBCUFDest * ud.AliqFCP / 100
		grupo := &ICMSUFDest{
			VBCUFDest:      fmtVal(vBCUFDest),
			PICMSUFDest:    fmtVal(ud.AliqInterna),
			PICMSInter:     fmtVal(ud.AliqInterestadual),
			PICMSInterPart: "100",
			VICMSUFDest:    fmtVal(vICMSUFDest),
			VICMSUFRemet:   fmtVal(vICMSUFRemet),
		}
		if ud.AliqFCP > 0 {
			grupo.VBCFCPUFDest = fmtVal(vBCUFDest)
			grupo.PFCPUFDest = fmtVal(ud.AliqFCP)
			grupo.VFCPUFDest = fmtVal(vFCPUFDest)
		}
		imp.ICMSUFDest = grupo
		tot.vICMSUFDest, tot.vICMSUFRemet, tot.vFCPUFDest = vICMSUFDest, vICMSUFRemet, vFCPUFDest
	}

	return imp, tot, nil
}

// aplicarIBSCBS monta o grupo IBSCBS do item sobre o imposto já calculado
// (ICMS/PIS/COFINS), valendo para todos os CRT — o ramo do Simples retorna
// antes do Regime Normal, por isso isto fica fora de montarImpostoTrib.
func aplicarIBSCBS(item EntradaItem, crt, tpRegime string, vFrete, vSeg, vOutro int64, impP *Imposto, totP *totaisItem) error {
	imp, tot := impP, totP
	vProd := item.Quantidade * item.VUnitario
	// MEI (CRT 4) não informa o grupo IBSCBS (NT 2026.005 §2.3): descartado
	// mesmo que o chamador passe.
	if item.IBSCBS != nil && crt != "4" {
		ib := item.IBSCBS
		forma := formaIBSCBS(crt, tpRegime, ib)
		// vBC do item (LC 214/2025 art. 12 §1º IV e VI, §2º III e V; NT
		// 2025.002-RTC v1.53, regra UB16-10): vProd + vFrete + vSeg + vOutro
		// - vDesc - vPIS - vCOFINS - vICMS - vICMSUFDest - vFCP -
		// vFCPUFDest - vICMSMono, em centavos, exatamente como saem no XML.
		// O builder não emite vFCP/vICMSMono/vII/vIS/vServ por item. Não
		// subtrai vICMSST, vFCPST nem vICMSDeson (fora da lista da UB16-10).
		// §2º V exclui ICMS/PIS/COFINS de 2026 a 2032 e esses tributos
		// acabam nessa janela, então deduz o que a nota carrega, sem
		// chave por ano.
		if ib.AliqIBSUF < 0 || ib.AliqIBSMun < 0 || ib.AliqCBS < 0 || ib.AliqIBSSN < 0 || ib.AliqCBSSN < 0 || ib.PercentualReducao < 0 || ib.PercentualReducao > 100 {
			return fmt.Errorf("IBSCBS: alíquota negativa ou redução fora de 0..100")
		}
		vBCc := centXML(vProd) + vFrete + vSeg + vOutro - centXML(item.VDesconto) -
			centXML(tot.vPIS) - centXML(tot.vCOFINS) - centXML(tot.vICMS) -
			centXML(tot.vICMSUFDest) - centXML(tot.vFCPUFDest)
		if vBCc < 0 {
			vBCc = 0 // vBC negativo é inválido no schema (TDec_1302)
		}
		vBCIBSCBS := float64(vBCc) / 100

		// Alíquotas em 1/10000 de ponto percentual, aritmética inteira.
		// gRed: com redução, pAliqEfet = alíquota × (1 - pRedAliq/100)
		// arredondada HALF_EVEN a 4 casas, e o valor sai DELA (NT v1.53
		// p. 45). pIBSUF/pIBSMun/pCBS continuam mostrando a nominal.
		redPct := ib.PercentualReducao
		if forma.AliqZerada {
			redPct = 0
		}
		red := int64(math.Round(redPct * 10000))
		aliq := func(a float64) (nominal, efet int64) {
			nominal = int64(math.Round(a * 10000))
			efet = nominal
			if red > 0 {
				efet = divHalfEven(uint64(nominal), uint64(1_000_000-red), 1_000_000)
			}
			return
		}
		aUF, aMun, aCBS := ib.AliqIBSUF, ib.AliqIBSMun, ib.AliqCBS
		if forma.AliqZerada { // CRT 2 sem regime regular: gIBSCBS com alíquota zerada
			aUF, aMun, aCBS = 0, 0, 0
		}
		nomUF, efUF := aliq(aUF)
		nomMun, efMun := aliq(aMun)
		nomCBS, efCBS := aliq(aCBS)

		// Cada valor do item é arredondado a centavos ANTES de entrar no
		// total: a SEFAZ soma os valores impressos nos itens e compara com
		// o W03. Somar o valor cru dá diferença de centavos entre o total e
		// a soma dos itens (cStat=1080 "Total de IBS UF difere da soma dos
		// itens"; NF-e 109 da ATUAR, 16 itens: itens 21,31 x total 21,29,
		// 06/11/2026). HALF_EVEN decimal: Calculadora RTC v1.7.2 / NBR 5891.
		cUF := divHalfEven(uint64(vBCc), uint64(efUF), 1_000_000)
		cMun := divHalfEven(uint64(vBCc), uint64(efMun), 1_000_000)
		cCBS := divHalfEven(uint64(vBCc), uint64(efCBS), 1_000_000)
		vIBSUF, vIBSMun := float64(cUF)/100, float64(cMun)/100
		vIBS := float64(cUF+cMun) / 100
		vCBS := float64(cCBS) / 100

		gIBSUF := GIBSUF{PIBSUF: fmtAliq(nomUF), VIBSUF: fmtVal(vIBSUF)}
		gIBSMun := GIBSMun{PIBSMun: fmtAliq(nomMun), VIBSMun: fmtVal(vIBSMun)}
		gCBS := GCBS{PCBS: fmtAliq(nomCBS), VCBS: fmtVal(vCBS)}
		if redPct > 0 {
			gIBSUF.GRed = &GRed{PRedAliq: fmtAliq(red), PAliqEfet: fmtAliq(efUF)}
			gIBSMun.GRed = &GRed{PRedAliq: fmtAliq(red), PAliqEfet: fmtAliq(efMun)}
			gCBS.GRed = &GRed{PRedAliq: fmtAliq(red), PAliqEfet: fmtAliq(efCBS)}
		}

		imp.IBSCBS = &IBSCBS{CST: ib.CST, ClassTrib: ib.ClassTrib}
		if forma.GIBSCBS {
			imp.IBSCBS.GIBSCBS = &GIBSCBS{
				VBC:     fmtVal(vBCIBSCBS),
				GIBSUF:  gIBSUF,
				GIBSMun: gIBSMun,
				VIBS:    fmtVal(vIBS),
				GCBS:    gCBS,
			}
			tot.temGIBSCBS = true
			tot.vBCIBSCBS, tot.vIBSUF, tot.vIBSMun, tot.vIBS, tot.vCBS = vBCIBSCBS, vIBSUF, vIBSMun, vIBS, vCBS
		}
		if forma.CBSSN {
			// Mesma base (vBC, UB16-10) e mesmo HALF_EVEN dos demais valores.
			sn := &GTribSN{}
			pCBS := int64(math.Round(ib.AliqCBSSN * 10000))
			vCBSSN := float64(divHalfEven(uint64(vBCc), uint64(pCBS), 1_000_000)) / 100
			sn.GCBSSN = GCBSSN{PCBSSN: fmtAliq(pCBS), VCBSSN: fmtVal(vCBSSN)}
			if forma.IBSSN {
				pIBS := int64(math.Round(ib.AliqIBSSN * 10000))
				vIBSSN := float64(divHalfEven(uint64(vBCc), uint64(pIBS), 1_000_000)) / 100
				sn.GIBSSN = &GIBSSN{PIBSSN: fmtAliq(pIBS), VIBSSN: fmtVal(vIBSSN)}
				tot.vIBSSN = vIBSSN
			}
			imp.IBSCBS.GTribSN = sn
			tot.temGTribSN, tot.vCBSSN = true, vCBSSN
		}
	}

	return nil
}

// formaIBSCBS aplica a tabela 2.3 da NT 2026.005 (CRT x tpRegimeIBSCBS) ou o
// override Forma. CST 620 (monofásico) nunca leva gTribSN.
func formaIBSCBS(crt, tp string, ib *EntradaIBSCBS) FormaIBSCBS {
	if ib.Forma != nil {
		return *ib.Forma
	}
	f := FormaIBSCBS{GIBSCBS: true}
	switch {
	case crt == "1" && tp == "":
		f = FormaIBSCBS{IBSSN: true, CBSSN: true}
	case crt == "2" && tp == "":
		f = FormaIBSCBS{GIBSCBS: true, AliqZerada: true, CBSSN: true}
	case crt == "3" && tp == "2":
		f.IBSSN, f.CBSSN = true, true
	case crt == "3" && tp == "3":
		f.CBSSN = true
	}
	if ib.CST == "620" {
		// gIBSCBSMono ainda não é montado pelo builder; mantém o gIBSCBS de sempre.
		return FormaIBSCBS{GIBSCBS: true}
	}
	return f
}

// stItem é o ICMS-ST prospectivo de um item, pronto para os grupos 10/30/70/SN201/SN202.
type stItem struct {
	mod, pMVA, pRed string // pMVA e pRed vazios = tag omitida
	vBC, vICMS      float64
}

// calcularST: vBCST = vProd × (1 + MVA) × (1 − redução da BC-ST); vICMSST =
// vBCST × alíquota ST − ICMS próprio (nunca negativo). pMVAST só existe com
// modBCST 4 (rejeições 932/933): com outra modalidade a base é o próprio vProd
// (modBCST 6, valor da operação); pauta/preço tabelado (0, 1, 2, 3, 5) não
// têm entrada de preço aqui.
func calcularST(item EntradaItem, vProd, vICMSProprio float64) (stItem, error) {
	e := item.ICMS
	st := stItem{mod: e.ModBCST}
	if st.mod == "" {
		st.mod = "4"
	}
	if e.PRedBCST < 0 || e.PRedBCST >= 100 {
		return stItem{}, fmt.Errorf("builder: redução da BC do ST %.2f%% fora de 0 a 100 (item %q)", e.PRedBCST, item.CProd)
	}
	mva := 0.0
	switch st.mod {
	case "4":
		mva = e.PMVAST
		st.pMVA = fmtVal(mva)
	case "6":
		if e.PMVAST != 0 {
			return stItem{}, fmt.Errorf("builder: pMVAST só vale com modBCST 4, não %s (item %q, rejeição 933)", st.mod, item.CProd)
		}
	default:
		return stItem{}, fmt.Errorf("builder: modBCST %q não suportado (item %q) — use 4 (MVA) ou 6 (valor da operação)", st.mod, item.CProd)
	}
	if e.PRedBCST > 0 {
		st.pRed = fmtVal(e.PRedBCST)
	}
	st.vBC = vProd * (1 + mva/100) * (1 - e.PRedBCST/100)
	st.vICMS = math.Max(st.vBC*e.AliqST/100-vICMSProprio, 0)
	return st, nil
}

// divHalfEven devolve round_half_even(n*m/d) em inteiros (128 bits no
// produto intermediário, sem estouro). Arredondamento ABNT NBR 5891.
func divHalfEven(n, m, d uint64) int64 {
	hi, lo := bits.Mul64(n, m)
	q, r := bits.Div64(hi, lo, d)
	if r2 := 2 * r; r2 > d || (r2 == d && q%2 == 1) {
		q++
	}
	return int64(q)
}

// fmtAliq imprime alíquota em 1/10000 de % no formato 3v2-4: 4 casas com os
// zeros finais aparados até o mínimo de 2 (0.1 -> "0.10", 0.035 -> "0.035").
func fmtAliq(v int64) string {
	s := fmt.Sprintf("%d.%04d", v/10000, v%10000)
	for i := 0; i < 2 && strings.HasSuffix(s, "0"); i++ {
		s = s[:len(s)-1]
	}
	return s
}

// centXML: centavos do valor como fmtVal o imprime no XML (a vBC tem de bater
// com a soma dos campos impressos, regra UB16-10).
func centXML(v float64) int64 {
	c, _ := strconv.ParseInt(strings.Replace(fmtVal(v), ".", "", 1), 10, 64)
	return c
}

func centavos(v float64) int64 { return int64(math.Round(v * 100)) }

// arred2 arredonda a centavos (meio para longe do zero), o mesmo valor que
// fmtVal imprime — para que a soma dos itens bata com o total impresso.
func arred2(v float64) float64 { return float64(centavos(v)) / 100 }

// liquidoCobranca devolve o vLiq da fatura em centavos: o informado, ou
// VOrig - VDesc quando vem zero.
func liquidoCobranca(c *EntradaCobranca) int64 {
	if c.VLiq != 0 {
		return centavos(c.VLiq)
	}
	return centavos(c.VOrig) - centavos(c.VDesc)
}

// montarCobranca monta o grupo <cobr> (entre transp e pag). Assume entrada já
// validada por validarCobranca.
func montarCobranca(c *EntradaCobranca) *Cobranca {
	if c == nil {
		return nil
	}
	fat := &Fatura{
		NFat:  c.NFat,
		VOrig: fmtVal(c.VOrig),
		VDesc: fmtValOmitZero(c.VDesc),
		VLiq:  fmtVal(float64(liquidoCobranca(c)) / 100),
	}
	cobr := &Cobranca{Fat: fat}
	for i, d := range c.Duplicatas {
		n := d.NDup
		if n == "" {
			n = fmt.Sprintf("%03d", i+1)
		}
		cobr.Dup = append(cobr.Dup, Duplicata{NDup: n, DVenc: d.DVenc.Format("2006-01-02"), VDup: fmtVal(d.VDup)})
	}
	return cobr
}

// validarCobranca confere o grupo Y contra as regras da SEFAZ e a coerência
// com o grupo de pagamento (YA).
func validarCobranca(e EntradaNFe) error {
	c := e.Cobranca
	if c == nil {
		return nil
	}
	if e.Mod == ModeloNFCe {
		return fmt.Errorf("NFC-e (mod=65) não admite cobrança/duplicatas (cStat 760)")
	}
	if centavos(c.VDesc) > centavos(c.VOrig) {
		return fmt.Errorf("desconto da fatura (R$ %s) maior que o valor original (R$ %s) (cStat 901)", fmtVal(c.VDesc), fmtVal(c.VOrig))
	}
	liq := liquidoCobranca(c)
	if c.VLiq != 0 && centavos(c.VLiq) != centavos(c.VOrig)-centavos(c.VDesc) {
		return fmt.Errorf("vLiq da fatura (R$ %s) difere de vOrig - vDesc (R$ %s) (cStat 902)", fmtVal(c.VLiq), fmtVal(float64(centavos(c.VOrig)-centavos(c.VDesc))/100))
	}
	if len(c.Duplicatas) == 0 {
		return nil
	}
	if liq <= 0 {
		return fmt.Errorf("fatura com duplicatas exige valor líquido maior que zero (cStat 905)")
	}
	dia := func(t time.Time) string { return t.Format("2006-01-02") }
	var soma int64
	for i, d := range c.Duplicatas {
		esperado := fmt.Sprintf("%03d", i+1)
		if d.NDup != "" && d.NDup != esperado {
			return fmt.Errorf("duplicata %d com nDup %q: a numeração tem que ser sequencial, esperado %q (cStat 852)", i+1, d.NDup, esperado)
		}
		if d.DVenc.IsZero() || dia(d.DVenc) < dia(e.DhEmi) {
			return fmt.Errorf("duplicata %d sem vencimento ou vencida antes da emissão (%s) (cStat 900)", i+1, dia(e.DhEmi))
		}
		if i > 0 && dia(d.DVenc) < dia(c.Duplicatas[i-1].DVenc) {
			return fmt.Errorf("duplicata %d vence antes da parcela anterior (cStat 850)", i+1)
		}
		soma += centavos(d.VDup)
	}
	if soma != liq {
		return fmt.Errorf("duplicatas somam R$ %s e o valor líquido da fatura é R$ %s (cStat 851)", fmtVal(float64(soma)/100), fmtVal(float64(liq)/100))
	}
	// Coerência com o grupo YA: duplicata só faz sentido com pagamento a prazo
	// em duplicata mercantil (14), boleto (15), depósito (16) ou outros (99).
	for _, p := range e.Pagamento {
		if p.APrazo && (p.Forma == "14" || p.Forma == "15" || p.Forma == "16" || p.Forma == "99") {
			return nil
		}
	}
	return fmt.Errorf("cobrança com duplicatas exige ao menos um pagamento a prazo (APrazo) com forma 14, 15, 16 ou 99")
}

// validarTpNF confere o tipo de operação (entrada/saída) contra modelo, CFOP
// e UF do destinatário.
func validarTpNF(e EntradaNFe) error {
	if e.TpNF != "" && e.TpNF != "0" && e.TpNF != "1" {
		return fmt.Errorf("TpNF inválido: %q (esperado \"0\"=entrada ou \"1\"=saída)", e.TpNF)
	}
	if e.TpNF == "0" && e.Mod == ModeloNFCe {
		return fmt.Errorf("NFC-e (mod=65) não pode ser de entrada, tpNF=0 (cStat 706)")
	}
	interestadual := e.Dest.End.UF != "" && e.Emitente.End.UF != e.Dest.End.UF
	for i, it := range e.Itens {
		if it.CFOP == "" {
			continue
		}
		g := it.CFOP[0]
		if e.TpNF == "0" {
			switch {
			case g == '5' || g == '6' || g == '7':
				return fmt.Errorf("item %d: CFOP %s é de saída mas a nota é de entrada, tpNF=0 (cStat 519)", i+1, it.CFOP)
			case g == '1' && interestadual:
				return fmt.Errorf("item %d: CFOP %s é de operação interna mas o remetente é de outra UF (cStat 733)", i+1, it.CFOP)
			case g == '2' && !interestadual:
				return fmt.Errorf("item %d: CFOP %s é interestadual mas o remetente é da mesma UF (cStat 732)", i+1, it.CFOP)
			case g == '3':
				return fmt.Errorf("item %d: CFOP %s é de importação, que a lib não suporta (exige DI/adição, cStat 525)", i+1, it.CFOP)
			}
		} else if g == '1' || g == '2' || g == '3' {
			return fmt.Errorf("item %d: CFOP %s é de entrada mas a nota é de saída, tpNF=1 (cStat 518)", i+1, it.CFOP)
		}
	}
	return nil
}

func montarPagamento(ps []EntradaPagamento) Pagamento {
	pag := Pagamento{}
	for _, p := range ps {
		indPag := "0"
		if p.APrazo {
			indPag = "1"
		}
		xPag := p.XPag
		if p.Forma == "99" && xPag == "" {
			xPag = "Outros" // xPag é obrigatório quando tPag=99
		}
		var card *Card
		// YA04-10: 03, 04 e 17 (PIX) exigem o grupo card (sem ele, cStat 391);
		// sem bandeira basta o tpIntegra (2 = não integrado). YA04-20: nos
		// demais tPag o card só vale para 10-13, 15 e 18, e só se houver dado.
		// Fora dessa lista o card nunca sai, mesmo com TBand.
		obrig := p.Forma == "03" || p.Forma == "04" || p.Forma == "17"
		opcional := (p.Forma == "10" || p.Forma == "11" || p.Forma == "12" || p.Forma == "13" ||
			p.Forma == "15" || p.Forma == "18") &&
			(p.TBand != "" || p.TpIntegra != "" || p.CNPJCredenciadora != "" || p.CAut != "")
		if obrig || opcional {
			tpIntegra := p.TpIntegra
			if tpIntegra == "" {
				tpIntegra = "2"
			}
			card = &Card{
				TpIntegra: tpIntegra,
				CNPJ:      FormatarCNPJ(p.CNPJCredenciadora),
				TBand:     p.TBand,
				CAut:      p.CAut,
			}
		}
		pag.DetPag = append(pag.DetPag, DetalhePag{
			IndPag: indPag,
			TPag:   p.Forma,
			XPag:   xPag,
			VPag:   fmtVal(p.Valor),
			Card:   card,
		})
	}
	if len(pag.DetPag) == 0 {
		pag.DetPag = []DetalhePag{{TPag: "90", VPag: "0.00"}} // sem pagamento
	}
	return pag
}

// fecharPagamento confere os pagamentos contra o total da nota. Pago a mais
// tem resposta única: a diferença é troco (sem vTroco a SEFAZ recusa). Pago
// a menos na NFC-e é recusado aqui (cStat 865), dizendo os dois valores.
func fecharPagamento(pag *Pagamento, vNFStr, mod string) error {
	vNF, _ := strconv.ParseFloat(vNFStr, 64)
	soma := 0.0
	for _, d := range pag.DetPag {
		v, _ := strconv.ParseFloat(d.VPag, 64)
		soma += v
	}
	switch {
	case centavos(soma) > centavos(vNF) && centavos(vNF) > 0:
		pag.VTroco = fmtVal(float64(centavos(soma)-centavos(vNF)) / 100)
	case mod == ModeloNFCe && centavos(soma) < centavos(vNF):
		return fmt.Errorf("pagamentos somam R$ %s e a nota é de R$ %s — na NFC-e o pagamento tem que cobrir o total (informe a forma de pagamento e o valor recebido)", fmtVal(soma), fmtVal(vNF))
	}
	return nil
}

// ── Validação mínima ─────────────────────────────────────────────────────────

func validarEntrada(e EntradaNFe) error {
	if len(FormatarCNPJ(e.Emitente.CNPJ)) != 14 {
		return fmt.Errorf("CNPJ do emitente inválido")
	}
	// UF tem que estar em EstadoCodigo (a lista canônica das 27 siglas), não só
	// ser não-vazia. UF inválida ("go", "XX") não dava erro nenhum antes: a
	// chave nascia com cUF=99 (fallback de NovaChave) e a transmissão caía no
	// SVRS em vez da SEFAZ do estado — documento fiscal endereçado errado, em
	// silêncio, por dois fallbacks que apontam pra lugares diferentes.
	if _, ok := EstadoCodigo[e.Emitente.End.UF]; !ok {
		return fmt.Errorf("UF do emitente inválida: %q (esperado a sigla de 2 letras maiúsculas, ex: \"GO\")", e.Emitente.End.UF)
	}
	if len(e.Itens) == 0 {
		return fmt.Errorf("NF-e sem itens")
	}
	if e.NNF == "" {
		return fmt.Errorf("número da nota obrigatório")
	}
	if e.Mod == ModeloNFCe && e.Dest.CNPJ != "" {
		return fmt.Errorf("NFC-e (mod=65) não aceita destinatário com CNPJ — use CPF ou deixe o destinatário sem identificação")
	}
	if e.Mod == ModeloNFCe && e.IndPres != "" && e.IndPres != "1" && e.IndPres != "4" {
		return fmt.Errorf("NFC-e só pode ser venda presencial (1) ou entrega em domicílio (4), veio indPres=%s", e.IndPres)
	}
	if e.ValorLiquido != "" && e.ValorLiquido != "sim" && e.ValorLiquido != "nao" {
		return fmt.Errorf("ValorLiquido %q inválido (use \"\", \"sim\" ou \"nao\")", e.ValorLiquido)
	}
	if e.Mod == ModeloNFCe && e.QRVersao != "" && e.QRVersao != QRVersao2 && e.QRVersao != QRVersao3 {
		return fmt.Errorf("NFC-e: QRVersao %q inválida (use \"2\" ou \"3\")", e.QRVersao)
	}
	if e.Mod == ModeloNFCe && e.QRVersao != QRVersao3 && e.CSC == "" {
		return fmt.Errorf("NFC-e (mod=65) com QR Code 2.00 exige CSC (Código de Segurança do Contribuinte) fornecido pela SEFAZ estadual; o QR Code 3.00 (QRVersao=\"3\") dispensa o CSC")
	}
	if err := validarTipoNotaCreditoDebito(e.FinNFe, e.TpNFDebito, e.TpNFCredito); err != nil {
		return err
	}
	if (e.FinNFe == "2" || e.FinNFe == "4") && e.ChaveNFeRef == "" {
		return fmt.Errorf("finNFe=%s exige ChaveNFeRef preenchida (44 dígitos da NF-e original)", e.FinNFe)
	}
	if e.TpEmis == "4" || e.TpEmis == "5" || e.TpEmis == "9" {
		if e.DhCont == "" {
			return fmt.Errorf("TpEmis=%s exige DhCont preenchida (data/hora entrada em contingência)", e.TpEmis)
		}
		if len(e.XJust) < 15 {
			return fmt.Errorf("TpEmis=%s exige XJust com pelo menos 15 caracteres (atual: %d)", e.TpEmis, len(e.XJust))
		}
	}
	if e.TpEmis == "9" && e.Mod != ModeloNFCe {
		return fmt.Errorf("TpEmis=9 (contingência offline) só vale para NFC-e (mod=65)")
	}
	// Destinatário identificado exige xNome (TString de 2 a 60 no schema).
	// Em homologação não checa: lá o nome é sobrescrito pelo texto que a
	// SEFAZ obriga, qualquer coisa que venha é descartada.
	if e.TpAmb != "2" && (e.Dest.CNPJ != "" || e.Dest.CPF != "") && strings.TrimSpace(e.Dest.Nome) == "" {
		return fmt.Errorf("destinatário com CNPJ/CPF exige o nome preenchido (xNome)")
	}
	// xProd também é obrigatório em todo item -- vazio só aparece na SEFAZ
	// como "Falha no Schema XML", sem dizer qual item nem qual campo.
	for i, item := range e.Itens {
		if strings.TrimSpace(item.Nome) == "" {
			return fmt.Errorf("item %d sem descrição (xProd)", i+1)
		}
	}
	if err := validarSimplesIBSCBS(e); err != nil {
		return err
	}
	if err := validarTpNF(e); err != nil {
		return err
	}
	if err := validarTransporte(e); err != nil {
		return err
	}
	return validarCobranca(e)
}

// exigeCAtivSN: NT 2026.005 §2.2 — CRT 1/2, ou CRT 3 com tpRegimeIBSCBS 2/3/4.
func exigeCAtivSN(crt, tp string) bool {
	return crt == "1" || crt == "2" || (crt == "3" && tp != "" && tp != "1")
}

// validarSimplesIBSCBS confere tpRegimeIBSCBS x CRT, cAtivSN e o override Forma
// (NT 2026.005). Erros nomeiam o item para não virar "Falha no Schema" na SEFAZ.
func validarSimplesIBSCBS(e EntradaNFe) error {
	crt, tp := e.Emitente.CRT, e.Emitente.TpRegimeIBSCBS
	switch {
	case tp == "":
	case tp == "1" && (crt == "1" || crt == "2"):
	case (tp == "2" || tp == "3" || tp == "4") && crt == "3":
	default:
		return fmt.Errorf("tpRegimeIBSCBS %q inválido para CRT %q (\"1\" só com CRT 1/2; \"2\", \"3\" e \"4\" só com CRT 3)", tp, crt)
	}
	for i, it := range e.Itens {
		switch it.CAtivSN {
		case "", "01", "02", "03", "04", "90":
		default:
			return fmt.Errorf("item %d: cAtivSN %q inválido (use 01, 02, 03, 04 ou 90)", i+1, it.CAtivSN)
		}
		if it.IBSCBS == nil || crt == "4" {
			continue
		}
		if it.CAtivSN == "" && exigeCAtivSN(crt, tp) {
			return fmt.Errorf("item %d: cAtivSN obrigatório para emitente do Simples Nacional (CRT %s, tpRegimeIBSCBS %q)", i+1, crt, tp)
		}
		if f := it.IBSCBS.Forma; f != nil && f.IBSSN && !f.CBSSN {
			return fmt.Errorf("item %d: Forma.IBSSN exige Forma.CBSSN (gCBSSN é obrigatório dentro de gTribSN)", i+1)
		}
	}
	return nil
}

// somarVProdLiq soma os vProdLiq já formatados, em centavos: a regra 1283
// (W01a-20) compara com a soma dos itens, não com a soma float crua.
// Vazio quando os itens não levam vProdLiq.
func somarVProdLiq(detalhes []Detalhe) string {
	if len(detalhes) == 0 || detalhes[0].Prod.VProdLiq == "" {
		return ""
	}
	centavos := int64(0)
	for _, d := range detalhes {
		v, _ := strconv.ParseFloat(d.Prod.VProdLiq, 64)
		centavos += int64(math.Round(v * 100))
	}
	return fmtVal(float64(centavos) / 100)
}

// ── Helpers de formatação ─────────────────────────────────────────────────────

func fmtVal(v float64) string {
	return fmt.Sprintf("%.2f", v)
}

func fmtValOmitZero(v float64) string {
	if v == 0 {
		return ""
	}
	return fmtVal(v)
}

func fmtQtd(v float64) string {
	return fmt.Sprintf("%.4f", v)
}

func ceanOuSemGTIN(ean string) string {
	if ean == "" {
		return "SEM GTIN"
	}
	return ean
}

// tiposNFDebito/tiposNFCredito: enumerações TTpNFDebito/TTpNFCredito do
// PL_010i (leiaute 1.60).
var (
	tiposNFDebito  = map[string]bool{"01": true, "02": true, "03": true, "04": true, "05": true, "06": true, "07": true, "08": true, "09": true}
	tiposNFCredito = map[string]bool{"01": true, "02": true, "03": true, "04": true, "05": true, "06": true}
)

// validarTipoNotaCreditoDebito aplica as regras de finalidade x tipo da NT
// 2025.002 v1.60 antes da SEFAZ: B25.1-10/20 e B25.2-10/20 (tipo só com a
// finalidade certa, e obrigatório nela) e B25.1-30 (rejeição 1289, em produção
// desde 14/12/2026: nota de débito 03 "Débitos de notas fiscais não processadas
// na apuração" e 08 "Desenquadramento do SN" estão bloqueadas).
func validarTipoNotaCreditoDebito(finNFe, tpDeb, tpCred string) error {
	switch finNFe {
	case "6":
		if tpDeb == "" {
			return fmt.Errorf("nota de débito (finNFe=6) exige TpNFDebito")
		}
		if !tiposNFDebito[tpDeb] {
			return fmt.Errorf("TpNFDebito %q inválido (01 a 09)", tpDeb)
		}
		if tpDeb == "03" || tpDeb == "08" {
			return fmt.Errorf("nota de débito tipo %s bloqueada pela SEFAZ desde 14/12/2026 (NT 2025.002 v1.60, regra B25.1-30, rejeição 1289)", tpDeb)
		}
		if tpCred != "" {
			return fmt.Errorf("TpNFCredito só vale para nota de crédito (finNFe=5)")
		}
	case "5":
		if tpCred == "" {
			return fmt.Errorf("nota de crédito (finNFe=5) exige TpNFCredito")
		}
		if !tiposNFCredito[tpCred] {
			return fmt.Errorf("TpNFCredito %q inválido (01 a 06)", tpCred)
		}
		if tpDeb != "" {
			return fmt.Errorf("TpNFDebito só vale para nota de débito (finNFe=6)")
		}
	default:
		if tpDeb != "" || tpCred != "" {
			return fmt.Errorf("TpNFDebito/TpNFCredito só valem com finNFe 6/5 (finNFe=%q)", finNFe)
		}
	}
	return nil
}

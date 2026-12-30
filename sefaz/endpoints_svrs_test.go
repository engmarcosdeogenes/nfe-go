package sefaz_test

import (
	"testing"

	"github.com/engmarcosdeogenes/nfe-go/sefaz"
)

// URLs exatas da SVRS para NF-e (modelo 55), conferidas em 30/12/2026 em
// https://dfe-portal.svrs.rs.gov.br/Nfe/Servicos. Exceção: a página não lista
// o CadConsultaCadastro de homologação; o host cad-homologacao existe no DNS.
func TestObterURL_SVRS_URLsExatas(t *testing.T) {
	const (
		prod  = "https://nfe.svrs.rs.gov.br/ws/"
		homol = "https://nfe-homologacao.svrs.rs.gov.br/ws/"
		cad   = "/ws/cadconsultacadastro/cadconsultacadastro4.asmx"
	)
	casos := []struct {
		srv         sefaz.Servico
		prod, homol string
	}{
		{sefaz.ServicoAutorizacao, prod + "NfeAutorizacao/NFeAutorizacao4.asmx", homol + "NfeAutorizacao/NFeAutorizacao4.asmx"},
		{sefaz.ServicoRetAutorizacao, prod + "NfeRetAutorizacao/NFeRetAutorizacao4.asmx", homol + "NfeRetAutorizacao/NFeRetAutorizacao4.asmx"},
		{sefaz.ServicoConsultaProtocolo, prod + "NfeConsulta/NfeConsulta4.asmx", homol + "NfeConsulta/NfeConsulta4.asmx"},
		{sefaz.ServicoRecepcaoEvento, prod + "recepcaoevento/recepcaoevento4.asmx", homol + "recepcaoevento/recepcaoevento4.asmx"},
		{sefaz.ServicoInutilizacao, prod + "nfeinutilizacao/nfeinutilizacao4.asmx", homol + "nfeinutilizacao/nfeinutilizacao4.asmx"},
		{sefaz.ServicoStatusServico, prod + "NfeStatusServico/NfeStatusServico4.asmx", homol + "NfeStatusServico/NfeStatusServico4.asmx"},
		{sefaz.ServicoConsultaCadastro, "https://cad.svrs.rs.gov.br" + cad, "https://cad-homologacao.svrs.rs.gov.br" + cad},
	}
	const es = "32"
	for _, c := range casos {
		if got := sefaz.ObterURL(es, c.srv, sefaz.Producao); got != c.prod {
			t.Errorf("ES %s produção:\n got %s\nwant %s", c.srv, got, c.prod)
		}
		if got := sefaz.ObterURL(es, c.srv, sefaz.Homologacao); got != c.homol {
			t.Errorf("ES %s homologação:\n got %s\nwant %s", c.srv, got, c.homol)
		}
	}

	// Eventos da Reforma vão para a SVRS qualquer que seja a UF (ex.: GO).
	if got, want := sefaz.ObterURL("52", sefaz.ServicoRecepcaoEventoSVRS, sefaz.Producao), prod+"recepcaoevento/recepcaoevento4.asmx"; got != want {
		t.Errorf("GO evento SVRS produção: got %s, want %s", got, want)
	}
}

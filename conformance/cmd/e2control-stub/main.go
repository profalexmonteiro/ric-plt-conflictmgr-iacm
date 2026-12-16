// Command e2control-stub sobe a E2_Control_API do CM fora do cluster, para
// testar a migração de um xApp sem RMR nem E2 Node: o mesmo e2control.Server,
// o mesmo cmf.Framework e o mesmo security.Guard do binário principal, com um
// forwarder que, em vez de enviar o RIC Control ao E2 Termination, imprime
// uma linha JSON por PDU em stdout ({"ranName":..., "pdu":"<hex>"}).
//
//	go run ./conformance/cmd/e2control-stub -listen 127.0.0.1:50051 \
//	    -mode enforce -cert server.crt -key server.key -ca client-ca.crt \
//	    -grant <uuid>=MRO -node 51380224=1=gnb_1
//
// Modo off dispensa TLS; o xApp se identifica pelo metadado x-iacm-source.
package main

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net"
	"os"
	"strings"
	"sync"

	"conflict-manager/cmf"
	"conflict-manager/e2control"
	"conflict-manager/security"
)

type list []string

func (l *list) String() string     { return strings.Join(*l, ",") }
func (l *list) Set(v string) error { *l = append(*l, v); return nil }

type printer struct {
	mu  sync.Mutex
	enc *json.Encoder
}

func (p *printer) SendControl(_ context.Context, n e2control.Node, pdu []byte) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.enc.Encode(map[string]string{"ranName": n.RanName, "cell": n.Cell, "pdu": hex.EncodeToString(pdu)})
}

func main() {
	listen := flag.String("listen", "127.0.0.1:50051", "endereço gRPC")
	mode := flag.String("mode", "off", "security.mode: off, permissive ou enforce")
	cert := flag.String("cert", "", "certificado do servidor (PEM)")
	key := flag.String("key", "", "chave do servidor (PEM)")
	ca := flag.String("ca", "", "CA dos clientes (PEM)")
	priority := flag.String("priority", "MRO,MLB", "prioridade do CR Agent")
	var grants, nodes list
	flag.Var(&grants, "grant", "uuid=Actor: concede e2.control em tudo (repetível)")
	flag.Var(&nodes, "node", "gnbId=cell=ranName (repetível; nenhum: gnbId é a célula)")
	flag.Parse()

	cfg := cmf.DefaultConfig()
	cfg.CR.Priority = strings.Split(*priority, ",")
	fw, err := cmf.New(cmf.NewMemoryDatabase(), cfg)
	if err != nil {
		log.Fatal(err)
	}
	sec := security.Config{Mode: security.Mode(*mode)}
	for _, g := range grants {
		id, actor, ok := strings.Cut(g, "=")
		if !ok {
			log.Fatalf("-grant %q: use uuid=Actor", g)
		}
		sec.Authz = append(sec.Authz, security.Grant{XAppID: id, Actor: actor,
			Operations: []string{security.OpE2Control}, Cells: []string{"*"}, Parameters: []string{"*"}, E2Nodes: []string{"*"}})
	}
	guard, err := security.New(sec, nil, nil)
	if err != nil {
		log.Fatal(err)
	}
	var ecfg e2control.Config
	for _, n := range nodes {
		f := strings.SplitN(n, "=", 3)
		if len(f) != 3 {
			log.Fatalf("-node %q: use gnbId=cell=ranName", n)
		}
		ecfg.Nodes = append(ecfg.Nodes, e2control.Node{GnbID: f[0], Cell: f[1], RanName: f[2]})
	}
	srv, err := e2control.NewServer(fw, guard, &printer{enc: json.NewEncoder(os.Stdout)}, ecfg)
	if err != nil {
		log.Fatal(err)
	}
	g, err := e2control.NewGRPCServer(srv, security.TLSFiles{ServerCert: *cert, ServerKey: *key, ClientCA: *ca})
	if err != nil {
		log.Fatal(err)
	}
	lis, err := net.Listen("tcp", *listen)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Fprintf(os.Stderr, "e2control-stub: %s, mode %s\n", lis.Addr(), *mode)
	log.Fatal(g.Serve(lis))
}

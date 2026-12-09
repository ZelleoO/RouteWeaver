package main

import (
	"encoding/binary"
	"crypto/tls"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"time"
	"time"
)

func main() {
	if len(os.Args) != 3 {
		log.Fatal("usage: dohserver <certificate.pem> <private-key.pem>")
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/dns-query", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "POST required", http.StatusMethodNotAllowed)
			return
		}
		query, err := io.ReadAll(io.LimitReader(r.Body, 4096))
		if err != nil {
			http.Error(w, "invalid DNS request", http.StatusBadRequest)
			return
		}
		response, err := dnsResponse(query)
		if err != nil {
			http.Error(w, "invalid DNS message", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/dns-message")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(response)
	})
	server := &http.Server{
		Addr:              "127.0.0.1:8443",
		Handler:           mux,
		ReadHeaderTimeout: 3 * time.Second,
	}
	go serveDoT(os.Args[1], os.Args[2])
	log.Fatal(server.ListenAndServeTLS(os.Args[1], os.Args[2]))
}

func serveDoT(certPath, keyPath string) {
	certificate, err := tls.LoadX509KeyPair(certPath, keyPath)
	if err != nil {
		log.Fatal(err)
	}
	listener, err := tls.Listen("tcp", "127.0.0.1:8853", &tls.Config{Certificates: []tls.Certificate{certificate}, MinVersion: tls.VersionTLS12})
	if err != nil {
		log.Fatal(err)
	}
	for {
		connection, err := listener.Accept()
		if err != nil {
			log.Fatal(err)
		}
		go handleDoT(connection)
	}
}

func handleDoT(connection net.Conn) {
	defer connection.Close()
	_ = connection.SetDeadline(time.Now().Add(5 * time.Second))
	var length [2]byte
	if _, err := io.ReadFull(connection, length[:]); err != nil {
		return
	}
	query := make([]byte, int(binary.BigEndian.Uint16(length[:])))
	if _, err := io.ReadFull(connection, query); err != nil {
		return
	}
	response, err := dnsResponse(query)
	if err != nil {
		return
	}
	binary.BigEndian.PutUint16(length[:], uint16(len(response)))
	if _, err := connection.Write(length[:]); err != nil {
		return
	}
	_, _ = connection.Write(response)
}

func dnsResponse(query []byte) ([]byte, error) {
	if len(query) < 17 {
		return nil, fmt.Errorf("DNS message is too short")
	}
	offset := 12
	for offset < len(query) && query[offset] != 0 {
		labelLength := int(query[offset])
		if labelLength > 63 || offset+labelLength+1 > len(query) {
			return nil, fmt.Errorf("invalid DNS question name")
		}
		offset += labelLength + 1
	}
	if offset+5 > len(query) {
		return nil, fmt.Errorf("incomplete DNS question")
	}
	qtype := binary.BigEndian.Uint16(query[offset+1 : offset+3])
	question := query[12 : offset+5]
	answerCount := uint16(0)
	if qtype == 1 {
		answerCount = 1
	}
	header := make([]byte, 12)
	copy(header[:2], query[:2])
	header[2], header[3] = 0x81, 0x80
	copy(header[4:6], query[4:6])
	binary.BigEndian.PutUint16(header[6:8], answerCount)
	response := append(header, question...)
	if answerCount == 0 {
		return response, nil
	}
	answer := []byte{0xc0, 0x0c, 0x00, 0x01, 0x00, 0x01, 0x00, 0x00, 0x00, 0x3c, 0x00, 0x04}
	answer = append(answer, net.ParseIP("100.64.1.1").To4()...)
	return append(response, answer...), nil
}

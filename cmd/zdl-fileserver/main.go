// Comando zdl-fileserver: servidor HTTP de archivos para probar los métodos
// en local. Tiene login, subida, descarga y borrado. No es para producción.
package main

import (
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"

	"github.com/techdev-ortiz/zdl/internal/methods/httpfile/testserver"
)

func main() {
	addr := flag.String("addr", "127.0.0.1:9100", "dirección donde escuchar")
	user := flag.String("usuario", "ana", "usuario de la cuenta")
	pass := flag.String("clave", "clave", "clave de la cuenta")
	flag.Parse()

	if len(os.Args) > 1 && os.Args[1] == "help" {
		fmt.Println("zdl-fileserver [-addr 127.0.0.1:9100] [-usuario ana] [-clave clave]")
		return
	}

	files := testserver.New(*user, *pass)
	log.Printf("servidor de archivos en http://%s (usuario %s)", *addr, *user)
	if err := http.ListenAndServe(*addr, files.Handler()); err != nil {
		log.Fatal(err)
	}
}

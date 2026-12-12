package server

import (
	"fmt"
	"io"
	"text/tabwriter"

	"github.com/techdev-ortiz/zdl/internal/store"
)

// NewLicense crea una licencia en la base y devuelve la clave.
func NewLicense(st *store.Store, name string) (store.License, error) {
	lic, err := st.CreateLicense(name)
	if err != nil {
		return store.License{}, err
	}
	if err := st.AddEvent(lic.ID, "licencia_nueva", name); err != nil {
		return store.License{}, err
	}
	return lic, nil
}

// PrintLicenses escribe la lista de licencias en una tabla simple.
func PrintLicenses(w io.Writer, licenses []store.License) error {
	if len(licenses) == 0 {
		_, err := fmt.Fprintln(w, "No hay licencias.")
		return err
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	if _, err := fmt.Fprintln(tw, "CLAVE\tNOMBRE\tESTADO\tEQUIPO"); err != nil {
		return err
	}
	for _, lic := range licenses {
		device := lic.Device
		if device == "" {
			device = "-"
		}
		if _, err := fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", lic.Key, lic.Name, lic.State, device); err != nil {
			return err
		}
	}
	return tw.Flush()
}

//go:build !windows

package client

// platformMachineID devuelve un identificador de la plataforma si existe.
// En Linux, Termux y macOS la huella usa machine-id y el nombre del equipo.
func platformMachineID() (string, error) {
	return "", nil
}

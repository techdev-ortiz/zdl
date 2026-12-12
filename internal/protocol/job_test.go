package protocol

import "testing"

func TestJobPlanCarriesMethodSessions(t *testing.T) {
	in := JobPlan{
		UID:      "abc",
		Name:     "archivo.bin",
		Hash:     "00",
		State:    JobReady,
		Revision: 2,
		Size:     5 << 20,
		PartSize: 2 << 20,
		Parts: []JobPart{
			{Index: 0, Offset: 0, Size: 2 << 20, SHA256: "aa", Method: "revenfermeria", URL: "https://x/1", State: PartReady},
			{Index: 1, Offset: 2 << 20, Size: 1 << 20, SHA256: "bb", Method: "revenfermeria", URL: "https://x/2", State: PartReady},
		},
		Sessions: []MethodSession{
			{Method: "revenfermeria", Base: "https://rev/index.php/enf", Cookie: "OJSSID=secreto"},
		},
	}
	raw, err := EncodeJobPlan(in)
	if err != nil {
		t.Fatalf("EncodeJobPlan: %v", err)
	}
	out, err := DecodeJobPlan(raw)
	if err != nil {
		t.Fatalf("DecodeJobPlan: %v", err)
	}
	if len(out.Sessions) != 1 {
		t.Fatalf("sesiones: %d", len(out.Sessions))
	}
	got := out.Sessions[0]
	if got.Method != in.Sessions[0].Method || got.Base != in.Sessions[0].Base || got.Cookie != in.Sessions[0].Cookie {
		t.Fatalf("sesión distinta: %+v", got)
	}
	if len(out.Parts) != 2 || out.Parts[1].URL != "https://x/2" {
		t.Fatalf("partes distintas: %+v", out.Parts)
	}
}

func TestJobSessionRequestRoundTrip(t *testing.T) {
	in := JobSessionRequest{UID: "abc", Method: "revenfermeria"}
	raw, err := EncodeJobSessionRequest(in)
	if err != nil {
		t.Fatal(err)
	}
	out, err := DecodeJobSessionRequest(raw)
	if err != nil {
		t.Fatal(err)
	}
	if out != in {
		t.Fatalf("ida y vuelta distinta: %+v", out)
	}
}

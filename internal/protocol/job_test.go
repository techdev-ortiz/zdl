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

func TestJobPlanMarksDownMethod(t *testing.T) {
	in := JobPlan{
		UID:     "abc",
		State:   JobReady,
		Message: "el método revenfermeria ya no sirve",
		Sessions: []MethodSession{
			{Method: "revenfermeria", Base: "https://rev", Cookie: "OJSSID=viva"},
			{Method: "httpfile", Down: true},
		},
	}
	raw, err := EncodeJobPlan(in)
	if err != nil {
		t.Fatal(err)
	}
	out, err := DecodeJobPlan(raw)
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Sessions) != 2 {
		t.Fatalf("sesiones: %d", len(out.Sessions))
	}
	if out.Sessions[0].Down {
		t.Fatal("la sesión viva quedó marcada caída")
	}
	if !out.Sessions[1].Down {
		t.Fatal("la sesión caída no se marcó")
	}
}

// El plan más pequeño que lleva una sesión es el de preparación, sin partes:
// cabe en un solo trozo y la sesión llega entera.
func TestJobPlanWithSessionFitsOneChunk(t *testing.T) {
	plan := JobPlan{
		UID:      "a",
		State:    JobPreparing,
		Revision: 1,
		Sessions: []MethodSession{
			{Method: "m", Base: "b", Cookie: "OJSSID=c"},
		},
	}
	raw, err := EncodeJobPlan(plan)
	if err != nil {
		t.Fatalf("EncodeJobPlan: %v", err)
	}
	if len(raw) > MaxChunkData {
		t.Fatalf("el plan mide %d bytes y no cabe en un trozo", len(raw))
	}
	frags, err := SplitMessage(KindJobPlan, raw)
	if err != nil {
		t.Fatal(err)
	}
	if len(frags) != 1 {
		t.Fatalf("trozos del plan: %d", len(frags))
	}
	got, err := reassemblePlan(frags)
	if err != nil {
		t.Fatalf("rearmar: %v", err)
	}
	if got.State != JobPreparing {
		t.Fatalf("estado del plan: %q", got.State)
	}
	if len(got.Sessions) != 1 || got.Sessions[0].Cookie != "OJSSID=c" {
		t.Fatalf("sesión distinta: %+v", got.Sessions)
	}
}

// Un plan de verdad, con una parte y su sesión, pasa de un trozo: se parte y
// se rearma con el mismo camino que los demás mensajes grandes.
func TestSmallJobPlanWithSessionSplits(t *testing.T) {
	plan := JobPlan{
		UID:      "abc",
		Name:     "archivo.bin",
		Hash:     "00",
		State:    JobReady,
		Revision: 1,
		Size:     2 << 20,
		PartSize: 2 << 20,
		Parts: []JobPart{
			{Index: 0, Offset: 0, Size: 2 << 20, SHA256: "aa", Method: "revenfermeria", URL: "https://rev/1", State: PartReady},
		},
		Sessions: []MethodSession{
			{Method: "revenfermeria", Base: "https://rev/index.php/enf", Cookie: "OJSSID=secreto"},
		},
	}
	raw, err := EncodeJobPlan(plan)
	if err != nil {
		t.Fatalf("EncodeJobPlan: %v", err)
	}
	frags, err := SplitMessage(KindJobPlan, raw)
	if err != nil {
		t.Fatal(err)
	}
	if len(frags) < 2 {
		t.Fatalf("un plan de %d bytes cupo en un trozo; se esperaba partir", len(raw))
	}
	got, err := reassemblePlan(frags)
	if err != nil {
		t.Fatalf("rearmar: %v", err)
	}
	if len(got.Parts) != 1 || got.Parts[0].URL != "https://rev/1" {
		t.Fatalf("partes distintas: %+v", got.Parts)
	}
	if len(got.Sessions) != 1 || got.Sessions[0].Cookie != "OJSSID=secreto" {
		t.Fatalf("sesión distinta: %+v", got.Sessions)
	}
}

// Un plan grande no cabe en un trozo: se parte como cualquier mensaje y se
// rearma con los trozos desordenados y repetidos, sin perder las sesiones.
func TestLargeJobPlanSplitsAndKeepsSessions(t *testing.T) {
	plan := JobPlan{
		UID:      "abc",
		Name:     "archivo.bin",
		Hash:     "00",
		State:    JobReady,
		Revision: 9,
		Size:     160 << 20,
		PartSize: 2 << 20,
	}
	for i := 0; i < 80; i++ {
		plan.Parts = append(plan.Parts, JobPart{
			Index:  i,
			Offset: int64(i) * 2 << 20,
			Size:   2 << 20,
			SHA256: "0123456789abcdef0123456789abcdef",
			Method: "revenfermeria",
			URL:    "https://revenfermeria.sld.cu/index.php/enf/api/v1/submissions/123/files/456/download/" + string(rune('a'+i%26)),
			State:  PartReady,
		})
	}
	cookie := "OJSSID=0123456789abcdef0123456789abcdef"
	plan.Sessions = []MethodSession{
		{Method: "revenfermeria", Base: "https://rev/index.php/enf", Cookie: cookie},
		{Method: "httpfile", Base: "http://127.0.0.1:9100", Cookie: cookie},
	}

	raw, err := EncodeJobPlan(plan)
	if err != nil {
		t.Fatalf("EncodeJobPlan: %v", err)
	}
	frags, err := SplitMessage(KindJobPlan, raw)
	if err != nil {
		t.Fatal(err)
	}
	if len(frags) < 3 {
		t.Fatalf("el plan de %d bytes se partió en %d trozos", len(raw), len(frags))
	}

	// Se entregan al revés y con un trozo repetido.
	asm := NewAssembler()
	var out []byte
	for i := len(frags) - 1; i >= 0; i-- {
		body, err := frags[i].Encode()
		if err != nil {
			t.Fatal(err)
		}
		f, err := DecodeFragment(body)
		if err != nil {
			t.Fatal(err)
		}
		done, kind, joined, err := asm.Add(7, f)
		if err != nil {
			t.Fatalf("trozo %d: %v", i, err)
		}
		if done {
			if kind != KindJobPlan {
				t.Fatalf("tipo del mensaje: %x", kind)
			}
			out = joined
			break
		}
	}
	if out == nil {
		t.Fatal("no se juntaron todos los trozos")
	}
	got, err := DecodeJobPlan(out)
	if err != nil {
		t.Fatalf("DecodeJobPlan: %v", err)
	}
	if len(got.Parts) != len(plan.Parts) {
		t.Fatalf("partes: %d de %d", len(got.Parts), len(plan.Parts))
	}
	if got.Parts[79].URL != plan.Parts[79].URL {
		t.Fatalf("la última parte cambió: %q", got.Parts[79].URL)
	}
	if len(got.Sessions) != 2 {
		t.Fatalf("sesiones: %d", len(got.Sessions))
	}
	for i, s := range got.Sessions {
		if s.Cookie != cookie || s.Base != plan.Sessions[i].Base {
			t.Fatalf("sesión %d distinta: %+v", i, s)
		}
	}
}

// reassemblePlan junta los trozos de un plan y lo lee.
func reassemblePlan(frags []Fragment) (JobPlan, error) {
	asm := NewAssembler()
	for _, f := range frags {
		done, _, out, err := asm.Add(1, f)
		if err != nil {
			return JobPlan{}, err
		}
		if done {
			return DecodeJobPlan(out)
		}
	}
	return JobPlan{}, ErrFragment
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

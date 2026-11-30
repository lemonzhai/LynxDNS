package geodata

import "testing"

func TestMalformedProtobufTerminates(t *testing.T) {
	for _, data := range [][]byte{{0x0a, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 1}, {0x0a, 20, 1}, {0x0f}, {0x09, 1}, {0x0a, 0x02, 0x12, 0xff}} {
		if validateProtoList(data, false) == nil {
			t.Errorf("accepted invalid structure %x", data)
		}
	}
}

func FuzzProtobufDecoder(f *testing.F) {
	f.Add([]byte{0x0a, 0xff})
	f.Add([]byte{0x08, 1})
	f.Add([]byte("@cn\n.example.test\n"))
	f.Fuzz(func(t *testing.T, data []byte) {
		decodeProtobufFields(data)
		parseGeositeData(data)
		parseGeoipData(data)
	})
}

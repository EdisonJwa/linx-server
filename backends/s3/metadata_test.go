package s3

import (
	"reflect"
	"testing"
	"time"

	"github.com/andreimarcu/linx-server/backends"
)

// TestMapMetadataFormat pins the object metadata keys and value encodings. The
// S3 backend has stored metadata under these names since before the AWS SDK
// migration, and objects written by the older build are still read back by
// unmapMetadata, so the format may not drift.
func TestMapMetadataFormat(t *testing.T) {
	m := backends.Metadata{
		Expiry:    time.Unix(1700000000, 0).UTC(),
		DeleteKey: "delete-key",
		Size:      42,
		Mimetype:  "text/plain",
		Sha256sum: "abc123",
		AccessKey: "access-key",
	}

	want := map[string]string{
		"Expiry":    "1700000000",
		"Deletekey": "delete-key",
		"Size":      "42",
		"Mimetype":  "text/plain",
		"Sha256sum": "abc123",
		"AccessKey": "access-key",
	}

	if got := mapMetadata(m); !reflect.DeepEqual(got, want) {
		t.Fatalf("mapMetadata = %#v, want %#v", got, want)
	}
}

// TestUnmapMetadataObjectsWrittenByV1 uses the exact map the previous SDK build
// produced, so a stored object keeps decoding after the migration.
func TestUnmapMetadataObjectsWrittenByV1(t *testing.T) {
	input := map[string]string{
		"Expiry":    "1700000000",
		"Deletekey": "delete-key",
		"Size":      "42",
		"Mimetype":  "text/plain",
		"Sha256sum": "abc123",
		"AccessKey": "access-key",
	}

	got, err := unmapMetadata(input)
	if err != nil {
		t.Fatalf("unmapMetadata returned an error: %v", err)
	}

	want := backends.Metadata{
		Expiry:    time.Unix(1700000000, 0),
		DeleteKey: "delete-key",
		Size:      42,
		Mimetype:  "text/plain",
		Sha256sum: "abc123",
		AccessKey: "access-key",
	}

	if !got.Expiry.Equal(want.Expiry) {
		t.Fatalf("Expiry = %v, want %v", got.Expiry, want.Expiry)
	}
	got.Expiry = want.Expiry
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("unmapMetadata = %#v, want %#v", got, want)
	}
}

// TestUnmapMetadataLegacyDeleteKey covers objects written before the key was
// renamed from Delete_key to Deletekey.
func TestUnmapMetadataLegacyDeleteKey(t *testing.T) {
	got, err := unmapMetadata(map[string]string{
		"Expiry":     "1700000000",
		"Size":       "42",
		"Delete_key": "legacy-delete-key",
	})
	if err != nil {
		t.Fatalf("unmapMetadata returned an error: %v", err)
	}
	if got.DeleteKey != "legacy-delete-key" {
		t.Fatalf("DeleteKey = %q, want the legacy key", got.DeleteKey)
	}
}

func TestUnmapMetadataRoundTrip(t *testing.T) {
	want := backends.Metadata{
		Expiry:    time.Unix(1700000000, 0),
		DeleteKey: "delete-key",
		Size:      1024,
		Mimetype:  "image/png",
		Sha256sum: "deadbeef",
		AccessKey: "access-key",
	}

	got, err := unmapMetadata(mapMetadata(want))
	if err != nil {
		t.Fatalf("unmapMetadata returned an error: %v", err)
	}
	if !got.Expiry.Equal(want.Expiry) {
		t.Fatalf("Expiry = %v, want %v", got.Expiry, want.Expiry)
	}
	got.Expiry = want.Expiry
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("round trip = %#v, want %#v", got, want)
	}
}

// TestUnmapMetadataMissingFields pins that an object without the metadata this
// backend writes is rejected instead of being read as a zero timestamp.
func TestUnmapMetadataMissingFields(t *testing.T) {
	cases := []struct {
		name  string
		input map[string]string
	}{
		{"no expiry", map[string]string{"Size": "42"}},
		{"no size", map[string]string{"Expiry": "1700000000"}},
		{"empty metadata", map[string]string{}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := unmapMetadata(tc.input); err == nil {
				t.Fatal("unmapMetadata accepted metadata without the required fields")
			}
		})
	}
}

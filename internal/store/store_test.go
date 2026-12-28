package store

import "testing"

// Al abrir una base con el nombre anterior de la tabla, las marcas de lo ya importado se conservan.
func TestRenombraImportados(t *testing.T) {
	dir := t.TempDir()
	db, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`ALTER TABLE imports_done RENAME TO spotdl_done; INSERT INTO spotdl_done VALUES('uno')`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	for range 2 { // la segunda vez ya no hay nada que renombrar
		if db, err = Open(dir); err != nil {
			t.Fatal(err)
		}
		var n int
		if err := db.QueryRow(`SELECT count(*) FROM imports_done WHERE job = 'uno'`).Scan(&n); err != nil || n != 1 {
			t.Fatalf("marcas: %d %v", n, err)
		}
		db.Close()
	}
}

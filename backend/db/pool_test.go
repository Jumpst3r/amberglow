package db

import (
	"fmt"
	"sync"
	"testing"
	"time"
)

// Production runs each process on a pool of a handful of connections (see
// DB_MAX_OPEN_CONNS and the connection budget in infra), with far more
// goroutines than that wanting the database at once: eight ingestion pipelines
// and the queue workers on a worker replica, every in-flight request on the
// API. These pin the two properties that makes safe.

func TestPoolSize(t *testing.T) {
	for _, tc := range []struct {
		env  string
		want int
	}{
		{"", defaultMaxOpenConns},
		{"6", 6},
		{" 4 ", 4},
		{"1", minMaxOpenConns},
		{"0", defaultMaxOpenConns},
		{"-3", defaultMaxOpenConns},
		{"lots", defaultMaxOpenConns},
	} {
		t.Setenv("DB_MAX_OPEN_CONNS", tc.env)
		if got := poolSize(); got != tc.want {
			t.Errorf("poolSize() with DB_MAX_OPEN_CONNS=%q = %d, want %d", tc.env, got, tc.want)
		}
	}
}

// Migrations must hand back every connection they check out. golang-migrate's
// WithInstance keeps one for the driver's lifetime, which on a pool of four
// would leave three for the process forever.
func TestMigrationsReturnTheirConnections(t *testing.T) {
	requireTestDB(t)
	if err := runMigrations(); err != nil {
		t.Fatalf("runMigrations: %v", err)
	}
	if inUse := DB.Stats().InUse; inUse != 0 {
		t.Errorf("%d connections still checked out after migrations, want 0", inUse)
	}
	if err := DB.Ping(); err != nil {
		t.Errorf("pool unusable after migrations: %v", err)
	}
}

// A bulk import on a pool far smaller than the number of goroutines using it:
// documents inserted and filed concurrently while the library list and the
// shared-collection tree are read. Every caller has to get through by waiting
// its turn; a read that takes a second connection while its rows still hold a
// first would instead let the callers each hold one and wait on each other
// for good.
func TestSmallPoolConcurrentImport(t *testing.T) {
	requireTestDB(t)
	DB.SetMaxOpenConns(2)
	t.Cleanup(func() { DB.SetMaxOpenConns(poolSize()) })

	ids := nestTree(t)
	if _, err := DB.Exec(`INSERT INTO collection_members (collection_id, user_id, permission)
	                      VALUES ($1, $2, 'read')`, ids["thesis"], nestReader); err != nil {
		t.Fatalf("sharing Thesis: %v", err)
	}
	collections := []string{ids["thesis"], ids["related"], ids["seminal"], ids["drafts"]}

	const papers = 48
	var wg sync.WaitGroup
	errs := make(chan error, papers*3)
	for i := 0; i < papers; i++ {
		wg.Add(3)
		go func(i int) {
			defer wg.Done()
			docID := fmt.Sprintf("70000000-0000-0000-0000-%012d", i)
			col := collections[i%len(collections)]
			doc := &Document{ID: docID, FileName: fmt.Sprintf("paper-%d.pdf", i),
				Description: "Imported paper", UserID: nestOwner, UserName: "Nest Owner", PageCount: 3}
			if err := InsertDocument(doc); err != nil {
				errs <- fmt.Errorf("InsertDocument %d: %w", i, err)
				return
			}
			if err := SetDocumentCollections(docID, []string{col}, col); err != nil {
				errs <- fmt.Errorf("SetDocumentCollections %d: %w", i, err)
			}
		}(i)
		go func() {
			defer wg.Done()
			docs := make([]Document, 0, papers)
			for j := 0; j < papers; j++ {
				docs = append(docs, Document{ID: fmt.Sprintf("70000000-0000-0000-0000-%012d", j)})
			}
			if err := AttachDocumentCollections(docs); err != nil {
				errs <- fmt.Errorf("AttachDocumentCollections: %w", err)
			}
		}()
		go func() {
			defer wg.Done()
			if _, err := ListSharedCollectionsForUser(nestReader); err != nil {
				errs <- fmt.Errorf("ListSharedCollectionsForUser: %w", err)
			}
		}()
	}

	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(30 * time.Second):
		stats := DB.Stats()
		// Lift the cap so the stuck callers drain and the cleanup's own
		// queries can get a connection, instead of the test hanging.
		DB.SetMaxOpenConns(0)
		t.Fatalf("concurrent import did not finish on a 2-connection pool: callers deadlocked (%+v)", stats)
	}
	close(errs)
	for err := range errs {
		t.Error(err)
	}

	var filed int
	if err := DB.QueryRow(`SELECT count(*) FROM documents WHERE user_id = $1 AND collection_id IS NOT NULL
	                         AND id::text LIKE '70000000-%'`, nestOwner).Scan(&filed); err != nil {
		t.Fatalf("counting imported documents: %v", err)
	}
	if filed != papers {
		t.Errorf("%d of %d imported papers filed, want all", filed, papers)
	}
}

package rag

import (
	"testing"

	pb "github.com/qdrant/go-client/qdrant"
)

func TestClonePointRewritesOwnershipAndKeepsVectors(t *testing.T) {
	src := &pb.RetrievedPoint{
		Id: pb.NewIDUUID("11111111-1111-1111-1111-111111111111"),
		Payload: map[string]*pb.Value{
			"text":           pb.NewValueString("chunk text"),
			"doc_id":         pb.NewValueString("tpl-doc"),
			"user_id":        pb.NewValueString("template@x.invalid"),
			"collection_id":  pb.NewValueString("tpl-col"),
			"collection_ids": pb.NewValueFromList(pb.NewValueString("tpl-col")),
			"deleted":        pb.NewValueString("true"),
			"chunk_index":    pb.NewValueInt(3),
		},
		Vectors: &pb.VectorsOutput{VectorsOptions: &pb.VectorsOutput_Vectors{Vectors: &pb.NamedVectorsOutput{
			Vectors: map[string]*pb.VectorOutput{
				vecText:       {Vector: &pb.VectorOutput_Dense{Dense: &pb.DenseVector{Data: []float32{0.1, 0.2}}}},
				vecTextSparse: {Vector: &pb.VectorOutput_Sparse{Sparse: &pb.SparseVector{Indices: []uint32{4, 9}, Values: []float32{1, 2}}}},
			},
		}}},
	}
	got, err := clonePoint(src, ChunkOwner{DocID: "new-doc", UserID: "reader@x", UserName: "R", CollectionID: "col", CollectionPath: "Scene understanding"})
	if err != nil {
		t.Fatal(err)
	}
	if got.GetId().GetUuid() == src.GetId().GetUuid() {
		t.Error("copy reuses the source point id")
	}
	p := got.GetPayload()
	for k, want := range map[string]string{"doc_id": "new-doc", "user_id": "reader@x", "collection_id": "col", "collection": "Scene understanding", "text": "chunk text"} {
		if p[k].GetStringValue() != want {
			t.Errorf("payload %s = %q, want %q", k, p[k].GetStringValue(), want)
		}
	}
	if _, ok := p["deleted"]; ok {
		t.Error("trash marker carried over")
	}
	if ids := p["collection_ids"].GetListValue().GetValues(); len(ids) != 1 || ids[0].GetStringValue() != "col" {
		t.Errorf("collection_ids = %v", ids)
	}
	if src.GetPayload()["doc_id"].GetStringValue() != "tpl-doc" {
		t.Error("source payload mutated")
	}
	vs := got.GetVectors().GetVectors().GetVectors()
	if d := vs[vecText].GetDense().GetData(); len(d) != 2 {
		t.Errorf("dense vector = %v", d)
	}
	if s := vs[vecTextSparse].GetSparse(); len(s.GetIndices()) != 2 || s.GetValues()[1] != 2 {
		t.Errorf("sparse vector = %v", s)
	}
}

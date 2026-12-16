package api_test

import (
	"net/http"
	"testing"
)

// typeNamed returns the link type whose outward name is name, from a list response.
func typeNamed(t *testing.T, types []obj, name string) obj {
	t.Helper()
	for _, linkType := range types {
		if linkType["outward_name"] == name {
			return linkType
		}
	}
	t.Fatalf("no link type %q in %v", name, types)
	return nil
}

func TestSeededLinkTypes(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin := e.register("admin")

	types := admin.expectList(http.StatusOK, "GET", "/api/link-types", nil)

	blocks := typeNamed(t, types, "blocks")
	if blocks["inward_name"] != "is blocked by" || blocks["blocks_target"] != true || blocks["board_id"] != nil {
		t.Fatalf("blocks: %v", blocks)
	}
	relates := typeNamed(t, types, "relates to")
	if relates["symmetric"] != true || relates["inward_name"] != "relates to" {
		t.Fatalf("relates: %v", relates)
	}
	if parent := typeNamed(t, types, "is parent of"); parent["inward_name"] != "is sub-task of" || parent["blocks_target"] != false {
		t.Fatalf("parent: %v", parent)
	}
}

func TestLinkTypePermissions(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin := e.register("admin")
	ada := e.register("ada")
	observer := e.register("observer")
	outsider := e.register("outsider")
	boardID := createBoard(ada, obj{"title": "Work"})
	ada.expect(http.StatusCreated, "POST", "/api/boards/"+boardID+"/members", obj{"user_id": observer.id, "role": "viewer"})
	newType := obj{"outward_name": "causes", "inward_name": "is caused by"}

	// Global types: instance admins only.
	ada.expectStatus(http.StatusForbidden, "POST", "/api/link-types", newType)
	global := admin.expect(http.StatusCreated, "POST", "/api/link-types", newType)
	ada.expectStatus(http.StatusForbidden, "PATCH", "/api/link-types/"+id(global), obj{"outward_name": "x"})
	ada.expectStatus(http.StatusForbidden, "DELETE", "/api/link-types/"+id(global), nil)

	// Board types: members of the board; observers read them, outsiders do not see the board.
	boardType := obj{"board_id": boardID, "outward_name": "needs", "inward_name": "is needed by"}
	observer.expectStatus(http.StatusForbidden, "POST", "/api/link-types", boardType)
	outsider.expectStatus(http.StatusNotFound, "POST", "/api/link-types", boardType)
	created := ada.expect(http.StatusCreated, "POST", "/api/link-types", boardType)
	if created["board_id"] != boardID {
		t.Fatalf("created: %v", created)
	}
	if got := observer.expectList(http.StatusOK, "GET", "/api/link-types?board_id="+boardID, nil); len(got) != 5 {
		t.Fatalf("observer sees %d types, want 3 seeded + causes + needs", len(got))
	}
	outsider.expectStatus(http.StatusNotFound, "GET", "/api/link-types?board_id="+boardID, nil)
	for _, linkType := range outsider.expectList(http.StatusOK, "GET", "/api/link-types", nil) {
		if linkType["outward_name"] == "needs" {
			t.Fatal("a board type leaked into the global list")
		}
	}
	observer.expectStatus(http.StatusForbidden, "PATCH", "/api/link-types/"+id(created), obj{"outward_name": "x"})
	outsider.expectStatus(http.StatusNotFound, "DELETE", "/api/link-types/"+id(created), nil)
	ada.expect(http.StatusOK, "PATCH", "/api/link-types/"+id(created), obj{"outward_name": "requires"})
	ada.expectStatus(http.StatusNoContent, "DELETE", "/api/link-types/"+id(created), nil)
}

func TestLinkTypeValidation(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin := e.register("admin")

	admin.expectStatus(http.StatusBadRequest, "POST", "/api/link-types", obj{"outward_name": " ", "inward_name": "x"})
	admin.expectStatus(http.StatusBadRequest, "POST", "/api/link-types", obj{"outward_name": "x", "inward_name": ""})
	admin.expectStatus(http.StatusBadRequest, "POST", "/api/link-types",
		obj{"outward_name": "x", "symmetric": true, "blocks_target": true})
	symmetric := admin.expect(http.StatusCreated, "POST", "/api/link-types", obj{"outward_name": " same as ", "symmetric": true})
	if symmetric["outward_name"] != "same as" || symmetric["inward_name"] != "same as" {
		t.Fatalf("symmetric type: %v", symmetric)
	}
}

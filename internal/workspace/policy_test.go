package workspace

import (
	"errors"
	"net/url"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func workspaceTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:"+url.QueryEscape(t.Name())+"?mode=memory&cache=shared"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	if err = db.AutoMigrate(Models()...); err != nil {
		t.Fatal(err)
	}
	sqlDB, _ := db.DB()
	t.Cleanup(func() { _ = sqlDB.Close() })
	return db
}
func storeWorkspace(t *testing.T, db *gorm.DB, values ...any) {
	t.Helper()
	for _, value := range values {
		if err := db.Create(value).Error; err != nil {
			t.Fatal(err)
		}
	}
}

func TestWorkspaceDepartmentInheritanceAndRevocation(t *testing.T) {
	db := workspaceTestDB(t)
	p := Policy{db}
	user := User{ID: "employee", OrgID: "org", Role: "employee", Active: true, DepartmentID: "child"}
	storeWorkspace(t, db, &user, &Department{ID: "parent", OrgID: "org", Name: "研发"}, &Department{ID: "child", OrgID: "org", Name: "算法", ParentID: "parent"}, &Library{ID: "kb", OrgID: "org"}, &Document{ID: "doc", LibraryID: "kb"}, &Grant{LibraryID: "kb", SubjectType: "department", SubjectID: "parent", Permission: "read"})
	if _, err := p.Document(user, "doc", "read"); err != nil {
		t.Fatal("parent department grant should cover child", err)
	}
	if _, err := p.Document(user, "doc", "upload"); !errors.Is(err, ErrDenied) {
		t.Fatal("read grant must not allow upload", err)
	}
	if err := db.Where("library_id = ?", "kb").Delete(&Grant{}).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := p.Document(user, "doc", "read"); !errors.Is(err, ErrDenied) {
		t.Fatal("revocation must take effect without restarting", err)
	}
}
func TestWorkspaceDocumentDenyOverridesRoleAndDepartmentAllows(t *testing.T) {
	db := workspaceTestDB(t)
	p := Policy{db}
	u := User{ID: "u", OrgID: "org", Role: "employee", Active: true, DepartmentID: "dept", Clearance: 3}
	storeWorkspace(t, db, &u, &Department{ID: "dept", OrgID: "org"}, &Role{ID: "r", OrgID: "org"}, &UserRole{UserID: "u", RoleID: "r"}, &Library{ID: "kb", OrgID: "org"}, &Document{ID: "doc", LibraryID: "kb", Classification: 2}, &Grant{LibraryID: "kb", SubjectType: "role", SubjectID: "r", Permission: "upload"}, &Rule{DocumentID: "doc", SubjectType: "role", SubjectID: "r", Effect: "allow"}, &Rule{DocumentID: "doc", SubjectType: "department", SubjectID: "dept", Effect: "deny"})
	if _, err := p.Document(u, "doc", "read"); !errors.Is(err, ErrDenied) {
		t.Fatal("deny should override allow", err)
	}
	if err := db.Where("effect = ?", "deny").Delete(&Rule{}).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := p.Document(u, "doc", "upload"); err != nil {
		t.Fatal(err)
	}
	u.Clearance = 1
	if _, err := p.Document(u, "doc", "read"); !errors.Is(err, ErrDenied) {
		t.Fatal("classification must be enforced", err)
	}
}
func TestWorkspaceIsolationAndAllowList(t *testing.T) {
	db := workspaceTestDB(t)
	p := Policy{db}
	u := User{ID: "u", OrgID: "org", Role: "employee", Active: true}
	storeWorkspace(t, db, &Library{ID: "kb", OrgID: "org"}, &Library{ID: "foreign", OrgID: "other"}, &Document{ID: "doc", LibraryID: "kb"}, &Grant{LibraryID: "kb", SubjectType: "user", SubjectID: "u", Permission: "read"}, &Grant{LibraryID: "foreign", SubjectType: "user", SubjectID: "u", Permission: "manage"}, &Rule{DocumentID: "doc", SubjectType: "user", SubjectID: "someone-else", Effect: "allow"})
	if _, err := p.Library(u, "foreign", "read"); !errors.Is(err, ErrDenied) {
		t.Fatal("foreign organization must stay inaccessible", err)
	}
	if _, err := p.Document(u, "doc", "read"); !errors.Is(err, ErrDenied) {
		t.Fatal("nonmatching document allowlist must deny", err)
	}
	if err := db.Where("document_id = ?", "doc").Delete(&Rule{}).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := p.Document(u, "doc", "read"); err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&Library{}).Where("id = ?", "kb").Update("archived", true).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := p.Document(u, "doc", "read"); !errors.Is(err, ErrDenied) {
		t.Fatal("archived library must deny", err)
	}
	u.Active = false
	if _, err := p.Library(u, "kb", "read"); !errors.Is(err, ErrDenied) {
		t.Fatal("disabled account must deny", err)
	}
}
func TestWorkspaceDepartmentCycleAndForeignParent(t *testing.T) {
	db := workspaceTestDB(t)
	p := Policy{db}
	storeWorkspace(t, db, &Department{ID: "a", OrgID: "org"}, &Department{ID: "b", OrgID: "org", ParentID: "a"}, &Department{ID: "other", OrgID: "foreign"})
	if err := p.ValidateParent("org", "a", "b"); err == nil {
		t.Fatal("cycle accepted")
	}
	if err := p.ValidateParent("org", "a", "other"); err == nil {
		t.Fatal("foreign parent accepted")
	}
	if err := p.ValidateParent("org", "b", "a"); err != nil {
		t.Fatal(err)
	}
}
func TestWorkspaceVersionNumbersAreUniquePerDocument(t *testing.T) {
	db := workspaceTestDB(t)
	storeWorkspace(t, db, &Version{ID: "v1", DocumentID: "doc", VersionNo: 1})
	if err := db.Create(&Version{ID: "v2", DocumentID: "doc", VersionNo: 1}).Error; err == nil {
		t.Fatal("duplicate version number accepted")
	}
}
func TestWorkspaceCompareTexts(t *testing.T) {
	for _, tc := range []struct {
		name, before, after string
		added, removed      int
		reordered           bool
	}{
		{"changed limit", "住宿标准300元\n需审批", "住宿标准500元\n需审批", 1, 1, false},
		{"same", "a\nb", "a\nb", 0, 0, false},
		{"duplicate removed", "a\na\nb", "a\nb", 0, 1, false},
		{"ordered", "a\nb", "b\na", 0, 0, true},
		{"empty", "", "新增条款", 1, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := CompareTexts(tc.before, tc.after)
			if len(got.Added) != tc.added || len(got.Removed) != tc.removed || got.Reordered != tc.reordered {
				t.Fatalf("unexpected comparison: %#v", got)
			}
		})
	}
}

func TestWorkspaceAnswerReferencesRejectInventedIDsAndRenumber(t *testing.T) {
	answer, ids, err := ValidateAnswer("标准为500元[3]。需审批[1]。", []int{3, 1, 3}, 4)
	if err != nil || answer != "标准为500元[2]。需审批[1]。" || len(ids) != 2 || ids[0] != 1 || ids[1] != 3 {
		t.Fatalf("unexpected normalization: %q %#v %v", answer, ids, err)
	}
	for _, tc := range []struct {
		answer  string
		sources []int
	}{{"回答[9]", []int{1}}, {"回答[1]", []int{9}}, {"回答", nil}, {"", []int{1}}} {
		if _, _, err := ValidateAnswer(tc.answer, tc.sources, 2); err == nil {
			t.Fatal("invalid answer references accepted")
		}
	}
}

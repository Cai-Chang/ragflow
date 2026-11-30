package workspace

import (
	"errors"
	"gorm.io/gorm"
)

var ErrDenied = errors.New("没有访问权限或资源不存在")

type Policy struct{ DB *gorm.DB }

func Rank(value string) int {
	switch value {
	case "read":
		return 1
	case "upload":
		return 2
	case "manage":
		return 3
	}
	return 0
}

// Subjects includes ancestors, so an upper department's grant covers its children.
func (p Policy) Subjects(u User) (map[string]bool, error) {
	out := map[string]bool{"user:" + u.ID: true}
	var roles []UserRole
	if err := p.DB.Where("user_id = ?", u.ID).Find(&roles).Error; err != nil {
		return nil, err
	}
	for _, r := range roles {
		out["role:"+r.RoleID] = true
	}
	parent := u.DepartmentID
	for parent != "" {
		if out["department:"+parent] {
			return nil, errors.New("部门层级存在循环")
		}
		var d Department
		if err := p.DB.Where("id = ? AND org_id = ?", parent, u.OrgID).First(&d).Error; err != nil {
			return nil, err
		}
		out["department:"+parent] = true
		parent = d.ParentID
	}
	return out, nil
}

func (p Policy) Library(u User, id, permission string) (Library, error) {
	var kb Library
	if !u.Active || Rank(permission) == 0 {
		return kb, ErrDenied
	}
	if err := p.DB.Where("id = ? AND org_id = ? AND archived = ?", id, u.OrgID, false).First(&kb).Error; err != nil {
		return kb, ErrDenied
	}
	if u.Role == "admin" {
		return kb, nil
	}
	subjects, err := p.Subjects(u)
	if err != nil {
		return kb, err
	}
	var grants []Grant
	if err = p.DB.Where("library_id = ?", id).Find(&grants).Error; err != nil {
		return kb, err
	}
	for _, g := range grants {
		if subjects[g.SubjectType+":"+g.SubjectID] && Rank(g.Permission) >= Rank(permission) {
			return kb, nil
		}
	}
	return kb, ErrDenied
}

func (p Policy) Document(u User, id, permission string) (Document, error) {
	var d Document
	if err := p.DB.Where("id = ? AND deleted = ?", id, false).First(&d).Error; err != nil {
		return d, ErrDenied
	}
	if _, err := p.Library(u, d.LibraryID, permission); err != nil {
		return d, err
	}
	if u.Role == "admin" {
		return d, nil
	}
	if u.Clearance < d.Classification {
		return d, ErrDenied
	}
	subjects, err := p.Subjects(u)
	if err != nil {
		return d, err
	}
	var rules []Rule
	if err = p.DB.Where("document_id = ?", id).Find(&rules).Error; err != nil {
		return d, err
	}
	hasAllow, allowed := false, false
	for _, r := range rules {
		match := subjects[r.SubjectType+":"+r.SubjectID]
		if r.Effect == "deny" && match {
			return d, ErrDenied
		}
		if r.Effect == "allow" {
			hasAllow = true
			allowed = allowed || match
		}
	}
	if hasAllow && !allowed {
		return d, ErrDenied
	}
	return d, nil
}

func (p Policy) ValidateParent(org, id, parent string) error {
	seen := map[string]bool{id: true}
	for parent != "" {
		if seen[parent] {
			return errors.New("部门不能循环归属")
		}
		seen[parent] = true
		var d Department
		if err := p.DB.Where("id = ? AND org_id = ?", parent, org).First(&d).Error; err != nil {
			return ErrDenied
		}
		parent = d.ParentID
	}
	return nil
}

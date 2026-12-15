package skills

import "testing"

func TestFrontMatterCarriesTheModelGate(t *testing.T) {
	doc := "---\nname: visual\ndescription: when the user wants a picture\nmodels: [multimodal, default]\nuser_invocable: false\ndisable_model_invocation: true\n---\nbody\n"
	m, body := SplitFrontMatter(doc)
	if body != "body\n" {
		t.Errorf("body = %q", body)
	}
	if len(m.Models) != 2 || m.Models[0] != "multimodal" || m.Models[1] != "default" {
		t.Errorf("models = %v", m.Models)
	}
	if m.UserInvocable == nil || *m.UserInvocable {
		t.Errorf("user_invocable = %v, want an explicit false", m.UserInvocable)
	}
	if !m.DisableModelInvocation {
		t.Error("disable_model_invocation was not read")
	}
}

func TestModelMayInvokeAndUserMayInvoke(t *testing.T) {
	no := false
	s := Skill{Models: []string{"multimodal"}}
	if !s.UserMayInvoke() {
		t.Error("a skill that says nothing about it is invocable")
	}
	if !s.ModelMayInvoke("") {
		t.Error("a run that declares no model class filters nothing")
	}
	if !s.ModelMayInvoke("Multimodal") {
		t.Error("the class match must not depend on case")
	}
	if s.ModelMayInvoke("default") {
		t.Error("a skill written for another class must not be offered")
	}
	s.DisableModelInvocation = true
	if s.ModelMayInvoke("multimodal") {
		t.Error("disable_model_invocation wins over the class it was written for")
	}
	s.UserInvocable = &no
	if s.UserMayInvoke() {
		t.Error("user_invocable: false keeps it out of the list a person picks from")
	}
}

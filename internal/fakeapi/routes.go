package fakeapi

import (
	"net/http"
)

func (s *Server) route(w http.ResponseWriter, r *http.Request, pat string, body []byte) {
	p := r.URL.Path
	switch r.Method + " " + pat {
	case "GET /operations/{id}":
		s.getOperation(w, idOf(p))

	case "POST /ssh-keys":
		var req struct {
			Name      string `json:"name"`
			PublicKey string `json:"public_key"`
		}
		if decodeStrict(body, &req) != nil || req.Name == "" || req.PublicKey == "" {
			problem(w, 422, "VALIDATION_FAILED", "bad ssh key")
			return
		}
		for _, k := range s.sshKeys {
			if k["name"] == req.Name {
				problem(w, 409, "SSH_KEY_NAME_TAKEN", "name taken")
				return
			}
		}
		id := s.nextID("key")
		k := map[string]any{"id": id, "name": req.Name, "fingerprint": "SHA256:test", "public_key": req.PublicKey}
		s.sshKeys[id] = k
		reply(w, 201, k)
	case "GET /ssh-keys":
		var data []map[string]any
		for _, k := range s.sshKeys {
			data = append(data, k)
		}
		reply(w, 200, map[string]any{"data": data, "next_cursor": nil})
	case "DELETE /ssh-keys/{id}":
		id := idOf(p)
		if _, ok := s.sshKeys[id]; !ok {
			problem(w, 404, "NOT_FOUND", "no such key")
			return
		}
		delete(s.sshKeys, id)
		reply(w, 204, nil)

	case "POST /security-groups":
		var req struct {
			Name  string `json:"name"`
			Rules []struct {
				Direction string `json:"direction"`
				Protocol  string `json:"protocol"`
				PortRange string `json:"port_range"`
				CIDR      string `json:"cidr"`
			} `json:"rules"`
		}
		if decodeStrict(body, &req) != nil || req.Name == "" || len(req.Rules) == 0 {
			problem(w, 422, "VALIDATION_FAILED", "bad group")
			return
		}
		id := s.nextID("sg")
		g := map[string]any{"id": id, "name": req.Name, "rules": req.Rules, "desired_state": "present", "observed_state": "pending"}
		s.groups[id] = g
		reply(w, 202, s.newOp("security_group.create", "security_group", id, func() { g["observed_state"] = "active" }))
	case "DELETE /security-groups/{id}":
		id := idOf(p)
		g, ok := s.groups[id]
		if !ok || g["desired_state"] == "deleted" {
			problem(w, 404, "NOT_FOUND", "no such group")
			return
		}
		for _, inst := range s.instances {
			if inst["security_group_id"] == id && inst["desired_state"] != "deleted" {
				problem(w, 409, "SECURITY_GROUP_IN_USE", "in use")
				return
			}
		}
		reply(w, 202, s.newOp("security_group.delete", "security_group", id, func() { g["desired_state"] = "deleted" }))

	case "GET /subnets/{id}":
		sub, ok := s.subnets[idOf(p)]
		if !ok {
			problem(w, 404, "NOT_FOUND", "no such subnet")
			return
		}
		reply(w, 200, sub)
	case "GET /subnets/{id}/firewall-rules":
		var data []map[string]any
		for _, rule := range s.rules {
			if rule["desired_state"] != "deleted" {
				data = append(data, rule)
			}
		}
		reply(w, 200, map[string]any{"data": data, "next_cursor": nil, "system_rules": []map[string]any{
			{"number": 100, "direction": "egress", "protocol": "all", "cidr": "0.0.0.0/0", "action": "allow"},
		}})
	case "POST /subnets/{id}/firewall-rules":
		var req struct {
			Number    int    `json:"number"`
			Direction string `json:"direction"`
			Protocol  string `json:"protocol"`
			PortStart int    `json:"port_start"`
			PortEnd   int    `json:"port_end"`
			CIDR      string `json:"cidr"`
			Action    string `json:"action"`
		}
		if decodeStrict(body, &req) != nil || req.Number < 100 || req.Number > 9999 || req.CIDR == "" {
			problem(w, 422, "VALIDATION_FAILED", "bad rule")
			return
		}
		for _, rule := range s.rules {
			if rule["number"] == req.Number && rule["desired_state"] != "deleted" {
				problem(w, 409, "RULE_NUMBER_TAKEN", "taken")
				return
			}
		}
		id := s.nextID("fwr")
		rule := map[string]any{"id": id, "subnet_id": idOf(p), "number": req.Number, "protocol": req.Protocol,
			"cidr": req.CIDR, "port_start": req.PortStart, "desired_state": "present"}
		s.rules[id] = rule
		reply(w, 202, s.newOp("network_acl_rule.create", "network_acl_rule", id, nil))
	case "DELETE /firewall-rules/{id}":
		rule, ok := s.rules[idOf(p)]
		if !ok || rule["desired_state"] == "deleted" {
			problem(w, 404, "NOT_FOUND", "no such rule")
			return
		}
		reply(w, 202, s.newOp("network_acl_rule.delete", "network_acl_rule", rule["id"].(string), func() { rule["desired_state"] = "deleted" }))

	case "POST /instances":
		s.createInstance(w, body)
	case "GET /instance-orders/{id}":
		o, ok := s.orders[idOf(p)]
		if !ok {
			problem(w, 404, "NOT_FOUND", "no such order")
			return
		}
		if o["status"] == "paid" {
			final := s.OrderFinal
			if final == "" {
				final = "provisioned"
			}
			o["status"] = final
			if final != "provisioned" {
				o["failure_code"] = "INSUFFICIENT_CREDIT"
				s.instances[o["instance_id"].(string)]["desired_state"] = "deleted"
			}
		}
		reply(w, 200, o)
	case "GET /instances/{id}":
		inst, ok := s.instances[idOf(p)]
		if !ok || inst["observed_state"] == "deleted" {
			problem(w, 404, "NOT_FOUND", "no such instance")
			return
		}
		if inst["observed_state"] == "provisioning" {
			final := s.InstanceFinal
			if final == "" {
				final = "running"
			}
			inst["observed_state"] = final
			if final == "failed" {
				inst["failure"] = map[string]any{"code": "DEPLOY_FAILED", "reason": "The server could not be created."}
			}
		}
		reply(w, 200, inst)
	case "POST /instances/{id}/stop":
		inst, ok := s.instances[idOf(p)]
		if !ok {
			problem(w, 404, "NOT_FOUND", "no such instance")
			return
		}
		if len(body) > 0 {
			problem(w, 400, "VALIDATION_FAILED", "no body expected")
			return
		}
		if s.PowerLocked > 0 {
			s.PowerLocked--
			w.Header().Set("Retry-After", "7")
			problem(w, 409, "INSTANCE_POWER_LOCKED", "first boot")
			return
		}
		inst["observed_state"] = "stopping"
		reply(w, 202, s.newOp("instance.stop", "instance", inst["id"].(string), func() { inst["observed_state"] = "stopped" }))
	case "DELETE /instances/{id}":
		inst, ok := s.instances[idOf(p)]
		if !ok || inst["desired_state"] == "deleted" {
			problem(w, 404, "NOT_FOUND", "no such instance")
			return
		}
		for _, ip := range s.publicIPs {
			if ip["instance_id"] == inst["id"] && ip["desired_state"] != "deleted" {
				problem(w, 409, "INSTANCE_HAS_PUBLIC_IP", "release its public IP first")
				return
			}
		}
		reply(w, 202, s.newOp("instance.delete", "instance", inst["id"].(string), func() {
			inst["desired_state"] = "deleted"
			inst["observed_state"] = "deleted"
		}))

	case "POST /public-ips":
		var req struct {
			NetworkID  string `json:"network_id"`
			Purpose    string `json:"purpose"`
			InstanceID string `json:"instance_id"`
		}
		if decodeStrict(body, &req) != nil || req.NetworkID == "" {
			problem(w, 422, "VALIDATION_FAILED", "bad public ip")
			return
		}
		id := s.nextID("pip")
		ip := map[string]any{"id": id, "network_id": req.NetworkID, "purpose": req.Purpose, "address": nil,
			"instance_id": req.InstanceID, "desired_state": "present", "observed_state": "pending", "in_sync": false}
		s.publicIPs[id] = ip
		reply(w, 202, s.newOp("public_ip.create", "public_ip", id, func() {
			ip["address"] = "198.51.100.7"
			ip["observed_state"] = "active"
			ip["in_sync"] = true
		}))
	case "GET /public-ips/{id}":
		ip, ok := s.publicIPs[idOf(p)]
		if !ok {
			problem(w, 404, "NOT_FOUND", "no such ip")
			return
		}
		reply(w, 200, ip)
	case "DELETE /public-ips/{id}":
		ip, ok := s.publicIPs[idOf(p)]
		if !ok || ip["desired_state"] == "deleted" {
			problem(w, 404, "NOT_FOUND", "no such ip")
			return
		}
		reply(w, 202, s.newOp("public_ip.delete", "public_ip", ip["id"].(string), func() { ip["desired_state"] = "deleted" }))

	case "POST /images":
		s.createImage(w, body)
	case "GET /images":
		vis := r.URL.Query().Get("visibility")
		var data []map[string]any
		for _, img := range s.images {
			if img["status"] == "deleted" {
				continue
			}
			if vis == "" || vis == "all" || img["visibility"] == vis {
				data = append(data, img)
			}
		}
		reply(w, 200, map[string]any{"data": data, "next_cursor": nil})
	case "GET /images/{id}":
		img, ok := s.images[idOf(p)]
		if !ok || img["status"] == "deleted" {
			problem(w, 404, "NOT_FOUND", "no such image")
			return
		}
		if img["status"] == "creating" && img["_ready"] == true {
			final := s.ImageFinal
			if final == "" {
				final = "available"
			}
			img["status"] = final
		}
		out := map[string]any{}
		for k, v := range img {
			if k[0] != '_' {
				out[k] = v
			}
		}
		reply(w, 200, out)
	case "DELETE /images/{id}":
		img, ok := s.images[idOf(p)]
		if !ok || img["status"] == "deleted" || img["visibility"] != "private" {
			problem(w, 404, "NOT_FOUND", "no such image")
			return
		}
		reply(w, 202, s.newOp("image.delete", "image", img["id"].(string), func() { img["status"] = "deleted" }))

	default:
		problem(w, 404, "NOT_FOUND", "no such route")
	}
}

func (s *Server) getOperation(w http.ResponseWriter, id string) {
	op, ok := s.operations[id]
	if !ok {
		problem(w, 404, "NOT_FOUND", "no such operation")
		return
	}
	op.polls++
	status := "submitted"
	var failure any
	if op.polls >= 2 {
		if op.failCode != "" {
			status = "failed"
			failure = map[string]any{"code": op.failCode, "reason": "The change could not be made."}
		} else {
			status = "succeeded"
			if op.onSuccess != nil {
				op.onSuccess()
				op.onSuccess = nil
			}
		}
	}
	reply(w, 200, map[string]any{"id": op.id, "resource_type": op.resourceType, "resource_id": op.resourceID,
		"kind": op.kind, "status": status, "failure": failure})
}

func (s *Server) createInstance(w http.ResponseWriter, body []byte) {
	var req struct {
		Name            string            `json:"name"`
		PlanSlug        string            `json:"plan_slug"`
		ImageSlug       string            `json:"image_slug"`
		ImageID         string            `json:"image_id"`
		UserData        string            `json:"user_data"`
		SSHKeyID        string            `json:"ssh_key_id"`
		Region          string            `json:"region"`
		SubnetID        string            `json:"subnet_id"`
		NetworkID       string            `json:"network_id"`
		SecurityGroupID string            `json:"security_group_id"`
		Tags            map[string]string `json:"tags"`
		AgentEnabled    bool              `json:"agent_enabled"`
	}
	if err := decodeStrict(body, &req); err != nil || req.Name == "" || req.PlanSlug == "" {
		problem(w, 422, "VALIDATION_FAILED", "bad instance")
		return
	}
	if (req.ImageSlug == "") == (req.ImageID == "") {
		problem(w, 422, "IMAGE_REFERENCE_CONFLICT", "send image_slug or image_id")
		return
	}
	if _, ok := s.sshKeys[req.SSHKeyID]; !ok && req.SSHKeyID != "key_existing" {
		problem(w, 422, "SSH_KEY_NOT_FOUND", "unknown ssh key")
		return
	}
	if req.SecurityGroupID != "" && req.SubnetID != "" {
		problem(w, 422, "VALIDATION_FAILED", "security groups are for standard instances")
		return
	}
	id := s.nextID("inst")
	orderID := s.nextID("ord")
	inst := map[string]any{
		"id": id, "name": req.Name, "plan_id": "plan_1", "plan_slug": req.PlanSlug,
		"image_id": "img_ubuntu", "image_slug": req.ImageSlug, "os_family": "linux",
		"region": "af-abj", "zone": "af-abj-1", "desired_state": "running", "observed_state": "provisioning",
		"tags": req.Tags, "user_data_present": req.UserData != "", "ssh_key_id": req.SSHKeyID,
		"security_group_id": nil, "private_ipv4": "10.0.1.5", "public_ipv4": nil,
	}
	if req.ImageID != "" {
		inst["image_id"] = req.ImageID
	}
	if req.SecurityGroupID != "" {
		inst["security_group_id"] = req.SecurityGroupID
	}
	if req.SubnetID != "" {
		inst["subnet_id"] = req.SubnetID
		inst["network_id"] = "net_1"
	} else {
		inst["public_ipv4"] = s.PublicIPv4
	}
	s.instances[id] = inst
	order := map[string]any{"id": orderID, "instance_id": id, "status": "paid", "operation_id": nil,
		"failure_code": nil, "amount_minor": 150000, "currency": "NGN"}
	s.orders[orderID] = order
	resp := map[string]any{"order_id": orderID, "instance_id": id, "status": "paid", "operation_id": nil,
		"failure_code": nil, "amount_minor": 150000, "currency": "NGN"}
	w.Header().Set("Location", "/public/v1/instance-orders/"+orderID)
	reply(w, 202, resp)
}

func (s *Server) createImage(w http.ResponseWriter, body []byte) {
	var req struct {
		Name   string `json:"name"`
		Source struct {
			InstanceID string `json:"instance_id"`
			SnapshotID string `json:"snapshot_id"`
		} `json:"source"`
	}
	if err := decodeStrict(body, &req); err != nil || req.Name == "" || len(req.Name) > 64 {
		problem(w, 422, "VALIDATION_FAILED", "bad image")
		return
	}
	inst, ok := s.instances[req.Source.InstanceID]
	if !ok {
		problem(w, 404, "NOT_FOUND", "no such instance")
		return
	}
	if inst["observed_state"] != "stopped" {
		problem(w, 422, "IMAGE_SOURCE_NOT_STOPPED", "stop the instance first")
		return
	}
	id := s.nextID("cimg")
	img := map[string]any{"id": id, "slug": "", "name": req.Name, "version": "1", "zones": []string{"af-abj-1"},
		"os_family": "linux", "visibility": "private", "owner": "org", "status": "creating", "size_bytes": 2147483648,
		"min_disk_gb": 20, "source_instance_id": inst["id"], "source_image_id": inst["image_id"],
		"created_at": "2026-12-27T10:00:00Z"}
	s.images[id] = img
	reply(w, 202, s.newOp("image.create", "image", id, func() { img["_ready"] = true }))
}

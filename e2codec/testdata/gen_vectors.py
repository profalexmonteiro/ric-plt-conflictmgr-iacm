import sys, json
sys.path[:0] = [sys.argv[1], sys.argv[2]]
from asn1_defs import e2sm_kpm_rc, e2ap_2_3
RC = e2sm_kpm_rc.E2SM_KPM_RC
E2 = e2ap_2_3.E2AP_PDU_Descriptions.E2AP_PDU
out = {}
def msg(items):
    m = RC.E2SM_RC_ControlMessage
    m.set_val(("controlMessage-Format1", {"ranParameters-List": [
        {"ranParameterItem-ID": i, "ranParameterItem-valueType": ("ranParameter-Element", {"keyFlag": k, "ranParameter-Value": ("valueInt", v)})}
        for i, v, k in items]}))
    return m.to_aper().hex()
out["msg_two"] = msg([(2, 1500, False), (3, 80, False)])
out["msg_neg"] = msg([(1, -3000, True)])
out["msg_big"] = msg([(70000, 123456789, False), (4294967295, -129, False), (0, 0, False)])
h = RC.E2SM_RC_ControlHeader
h.set_val(("controlHeader-Format1", {"ueId": b"\x00\x00", "ric-ControlStyle-Type": 1, "ric-ControlAction-ID": 1}))
out["hdr"] = h.to_aper().hex()
def req(hdr, m, ack):
    ies = [{"id": 29, "criticality": "reject", "value": ("RICrequestID", {"ricRequestorID": 1001, "ricInstanceID": 1})},
           {"id": 5, "criticality": "reject", "value": ("RANfunctionID", 300)},
           {"id": 20, "criticality": "reject", "value": ("RICcallProcessID", b"\x00\x01")},
           {"id": 22, "criticality": "reject", "value": ("RICcontrolHeader", bytes.fromhex(hdr))},
           {"id": 23, "criticality": "reject", "value": ("RICcontrolMessage", bytes.fromhex(m))}]
    if ack is not None:
        ies.append({"id": 21, "criticality": "reject", "value": ("RICcontrolAckRequest", ack)})
    E2.set_val(("initiatingMessage", {"procedureCode": 4, "criticality": "ignore", "value": ("RICcontrolRequest", {"protocolIEs": ies})}))
    return E2.to_aper().hex()
out["req"] = req(out["hdr"], out["msg_two"], None)
out["req_ack"] = req(out["hdr"], out["msg_two"], "ack")
big = msg([(i, i * 1000, False) for i in range(1, 60)])
out["req_long"] = req(out["hdr"], big, "noAck")
out["msg_long"] = big
def resp(kind, cause=None, extra=()):
    ies = [{"id": 29, "criticality": "reject", "value": ("RICrequestID", {"ricRequestorID": 2048, "ricInstanceID": 103})},
           {"id": 5, "criticality": "reject", "value": ("RANfunctionID", 300)}]
    ies += list(extra)
    if kind == "ack":
        E2.set_val(("successfulOutcome", {"procedureCode": 4, "criticality": "reject", "value": ("RICcontrolAcknowledge", {"protocolIEs": ies})}))
    else:
        ies.append({"id": 1, "criticality": "ignore", "value": ("Cause", cause)})
        E2.set_val(("unsuccessfulOutcome", {"procedureCode": 4, "criticality": "reject", "value": ("RICcontrolFailure", {"protocolIEs": ies})}))
    return E2.to_aper().hex()
cpid = {"id": 20, "criticality": "reject", "value": ("RICcallProcessID", b"\x00\x01")}
outcome = {"id": 32, "criticality": "reject", "value": ("RICcontrolOutcome", b"\xaa\xbb\xcc")}
out["ack"] = resp("ack")
out["ack_full"] = resp("ack", extra=[cpid, outcome])
out["fail_ricrequest"] = resp("fail", ("ricRequest", "control-failed-to-execute"), [cpid])
out["fail_e2node"] = resp("fail", ("e2Node", "e2node-component-unknown"))
out["fail_misc"] = resp("fail", ("misc", "unspecified"), [outcome])
out["fail_protocol"] = resp("fail", ("protocol", "abstract-syntax-error-falsely-constructed-message"))
print(json.dumps(out, indent=1))

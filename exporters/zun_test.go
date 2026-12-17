package exporters

import (
	"strings"

	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/stretchr/testify/assert"
)

type ZunTestSuite struct {
	BaseOpenStackTestSuite
}

// The second page of containers is asked for at the URL of the first, with
// the marker of the "next" link: Zun leaves all_projects out of that link.
var zunExpectedUp = `
# HELP openstack_zun_agent_state agent_state
# TYPE openstack_zun_agent_state gauge
openstack_zun_agent_state{adminState="enabled",forced_down="false",hostname="zun-worker4.cloud.local",id="17",service="zun-compute",zone="nova"} 0
openstack_zun_agent_state{adminState="disabled",forced_down="false",hostname="zun-worker5.cloud.local",id="18",service="zun-compute",zone="nova"} 1
# HELP openstack_zun_capsule_status capsule_status
# TYPE openstack_zun_capsule_status gauge
openstack_zun_capsule_status{host="zun-worker4.cloud.local",name="pod-a",project_id="ac19c812536b4b06bd8c394353d683f3",status="Running",uuid="3e1b7f71-8f88-4e4f-ad3d-6a4b5e0f1b04"} 1
# HELP openstack_zun_container_status container_status
# TYPE openstack_zun_container_status gauge
openstack_zun_container_status{host="zun-worker4.cloud.local",name="batch",project_id="ac19c812536b4b06bd8c394353d683f3",status="Stopped",task_state="",uuid="1c9f5d5f-6d66-4c2d-8b1b-4e2f3c8d9f02"} 3
openstack_zun_container_status{host="zun-worker4.cloud.local",name="web-1",project_id="ac19c812536b4b06bd8c394353d683f3",status="Running",task_state="",uuid="0b8f4c4e-5c55-4b1c-9a0a-3d1f2b7c8e01"} 2
openstack_zun_container_status{host="zun-worker5.cloud.local",name="api",project_id="f0e1d2c3b4a5968778695a4b3c2d1e0f",status="Error",task_state="image_pulling",uuid="2d0a6e60-7e77-4d3e-9c2c-5f3a4d9e0a03"} 11
# HELP openstack_zun_total_capsules total_capsules
# TYPE openstack_zun_total_capsules gauge
openstack_zun_total_capsules 1
# HELP openstack_zun_total_containers total_containers
# TYPE openstack_zun_total_containers gauge
openstack_zun_total_containers 3
# HELP openstack_zun_up up
# TYPE openstack_zun_up gauge
openstack_zun_up 1
`

func (suite *ZunTestSuite) TestZunExporter() {
	err := testutil.CollectAndCompare(*suite.Exporter, strings.NewReader(zunExpectedUp))
	assert.NoError(suite.T(), err)
}

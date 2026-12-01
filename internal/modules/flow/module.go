package flow

import (
	"context"
	"fmt"

	"go.uber.org/zap"

	"github.com/MITEZ360/tenon/internal/model"
	"github.com/MITEZ360/tenon/internal/modules/message"
	"github.com/MITEZ360/tenon/internal/platform/modulekit"
	"github.com/MITEZ360/tenon/internal/platform/routekit"
)

func init() {
	modulekit.Register(modulekit.Spec{
		Pkg:   "github.com/MITEZ360/tenon/internal/modules/flow",
		Name:  "flow",
		Label: "工作流",
		Desc:  "轻量审批流：单线、或签、会签、条件跳过、加减签、回退与委托；关闭后相关页面与接口不可用",
		// 超时提醒依赖消息模块投递站内信；未启用时降级为日志留痕。
		DependsOn: []string{"message"},
		Models: []any{
			&model.Flow{}, &model.FlowInstance{}, &model.FlowTask{},
			&model.FlowRecord{}, &model.FlowDelegate{},
		},
		Menus: []modulekit.Menu{
			// 流程中心是模块私有目录：路径前缀与页面一致，模块被裁掉后
			// 目录与四个页面一起消失，不会在系统管理里留下孤立条目。
			{ID: "m_workflow", Name: "流程中心", Type: model.MenuDir, Path: "/workflow", Icon: "flow", Sort: 15},
			{ID: "m_flow_design", Parent: "m_workflow", Name: "流程设计", Type: model.MenuPage,
				Path: "/workflow/design", Icon: "flow", Perm: "flow:def:list", Sort: 1},
			{ID: "m_flow_def_create", Parent: "m_flow_design", Name: "新建流程", Type: model.MenuButton, Perm: "flow:def:create"},
			{ID: "m_flow_def_edit", Parent: "m_flow_design", Name: "编辑流程", Type: model.MenuButton, Perm: "flow:def:update"},
			{ID: "m_flow_def_del", Parent: "m_flow_design", Name: "删除流程", Type: model.MenuButton, Perm: "flow:def:delete"},
			{ID: "m_flow_instances", Parent: "m_workflow", Name: "我发起的", Type: model.MenuPage,
				Path: "/workflow/instances", Icon: "file-text", Perm: "flow:instance:list", Sort: 2},
			{ID: "m_flow_instance_create", Parent: "m_flow_instances", Name: "发起流程", Type: model.MenuButton, Perm: "flow:instance:create"},
			{ID: "m_flow_todo", Parent: "m_workflow", Name: "待办审批", Type: model.MenuPage,
				Path: "/workflow/tasks", Icon: "bell", Perm: "flow:task:list", Sort: 3},
			// 审批动作与待办列表分开：能看别人的待办列表（如流程管理员）
			// 不等于能替别人点头，这两个权限点不该捆绑。
			{ID: "m_flow_task_approve", Parent: "m_flow_todo", Name: "审批与转签", Type: model.MenuButton, Perm: "flow:task:approve"},
			{ID: "m_flow_delegates", Parent: "m_workflow", Name: "审批委托", Type: model.MenuPage,
				Path: "/workflow/delegates", Icon: "route", Perm: "flow:delegate:list", Sort: 4},
			{ID: "m_flow_delegate_create", Parent: "m_flow_delegates", Name: "新增委托", Type: model.MenuButton, Perm: "flow:delegate:create"},
			{ID: "m_flow_delegate_edit", Parent: "m_flow_delegates", Name: "编辑委托", Type: model.MenuButton, Perm: "flow:delegate:update"},
			{ID: "m_flow_delegate_del", Parent: "m_flow_delegates", Name: "删除委托", Type: model.MenuButton, Perm: "flow:delegate:delete"},
		},
		Jobs: []modulekit.Job{
			// 调度器走 cron.ParseStandard，只认 5 段（分 时 日 月 周）。
			{Name: "流程超时扫描", Cron: "*/5 * * * *", Handler: "flow.timeout", Params: "{}",
				Remark: "每 5 分钟扫描超时待办，按节点配置提醒或自动处理"},
		},
		Setup: setup,
	})
}

func setup(c *modulekit.Context) error {
	svc := NewService(c.DB, c.Log)
	h := NewHandler(svc)

	// 超时提醒走站内信：把 {title,content,userId} 交给 message 模块的发布契约；
	// 没有该模块时只留轨迹，不影响主流程。
	svc.Engine().Notify = func(ctx context.Context, instanceID, assigneeID, nodeName string) {
		c.Log.Info("流程节点超时",
			zap.String("instance", instanceID),
			zap.String("assignee", assigneeID),
			zap.String("node", nodeName))
		// 超时提醒走站内信：未启用 message 模块时只留日志。
		if m, ok := c.Lookup("message").(*message.Service); ok {
			_, _ = m.Send(ctx, &message.SendInput{
				Title:   "审批超时提醒",
				Content: fmt.Sprintf("节点「%s」的审批已超时（实例 %s），请及时处理。", nodeName, instanceID),
				Type:    "warning", Audience: "user", UserIDs: []string{assigneeID},
				Link: "/workflow/tasks",
			}, "system", "系统")
		}
	}

	c.Job("flow.timeout", func(ctx context.Context, _ map[string]any) (string, error) {
		n, err := svc.Engine().ScanTimeout(ctx)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("扫描完成，处理 %d 条", n), nil
	})

	c.Authed(func(g *routekit.Router) {
		// 流程定义
		g.GET("/flows", routekit.Perm("flow:def:list"), h.ListFlows)
		g.GET("/flows/:id", routekit.Perm("flow:def:list"), h.GetFlow)
		g.POST("/flows", routekit.Perm("flow:def:create"), h.CreateFlow)
		g.PUT("/flows/:id", routekit.Perm("flow:def:update"), h.UpdateFlow)
		g.PUT("/flows/:id/status", routekit.Perm("flow:def:update"), h.SetFlowStatus)
		g.DELETE("/flows/:id", routekit.Perm("flow:def:delete"), h.DeleteFlow)

		// 流程实例
		g.POST("/flow-instances", routekit.Perm("flow:instance:create"), h.Start)
		g.GET("/flow-instances", routekit.Perm("flow:instance:list"), h.ListInstances)
		g.GET("/flow-instances/:id", routekit.Perm("flow:instance:list"), h.InstanceDetail)
		g.POST("/flow-instances/:id/cancel", routekit.Perm("flow:instance:list"), h.CancelInstance)
		g.POST("/flow-instances/:id/rollback", routekit.Perm("flow:instance:list"), h.Rollback)

		// 任务
		g.GET("/flow-tasks", routekit.Perm("flow:task:list"), h.ListTasks)
		g.GET("/flow-tasks/:id", routekit.Perm("flow:task:list"), h.GetTask)
		g.POST("/flow-tasks/:id/approve", routekit.Perm("flow:task:approve"), h.Approve)
		g.POST("/flow-tasks/:id/reject", routekit.Perm("flow:task:approve"), h.Reject)
		g.POST("/flow-tasks/:id/transfer", routekit.Perm("flow:task:approve"), h.Transfer)
		g.POST("/flow-tasks/:id/addsign", routekit.Perm("flow:task:approve"), h.AddSign)
		g.POST("/flow-tasks/:id/removesign", routekit.Perm("flow:task:approve"), h.RemoveSign)
		g.POST("/flow-tasks/timeout-scan", routekit.Perm("flow:task:approve"), h.TimeoutScan)

		// 委托
		g.GET("/flow-delegates", routekit.Perm("flow:delegate:list"), h.ListDelegates)
		g.POST("/flow-delegates", routekit.Perm("flow:delegate:create"), h.CreateDelegate)
		g.PUT("/flow-delegates/:id", routekit.Perm("flow:delegate:update"), h.UpdateDelegate)
		g.DELETE("/flow-delegates/:id", routekit.Perm("flow:delegate:delete"), h.DeleteDelegate)
	})
	return nil
}

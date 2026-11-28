package k8s

import (
	"context"
	"fmt"
	"log"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
)

// Client wraps a Kubernetes clientset for managing ephemeral PR Jobs.
type Client struct {
	clientset kubernetes.Interface
	namespace string
}

// NewClient creates a new Kubernetes client. If kubeConfigPath is empty,
// it falls back to in-cluster config.
func NewClient(kubeConfigPath, namespace string) (*Client, error) {
	var config *rest.Config
	var err error

	if kubeConfigPath != "" {
		config, err = clientcmd.BuildConfigFromFlags("", kubeConfigPath)
	} else {
		config, err = rest.InClusterConfig()
	}
	if err != nil {
		return nil, fmt.Errorf("building k8s config: %w", err)
	}

	clientset, err := kubernetes.NewForConfig(config)
	if err != nil {
		return nil, fmt.Errorf("creating k8s clientset: %w", err)
	}

	return &Client{
		clientset: clientset,
		namespace: namespace,
	}, nil
}

// JobSpec defines the parameters for an ephemeral PR sandbox Job.
type JobSpec struct {
	JobName           string
	PRNumber          int
	RepoOwner         string
	RepoName          string
	PRBranch          string
	GitHubToken       string
	Image             string
	ActiveDeadlineSec int64
	CPURequest        string
	CPULimit          string
	MemoryRequest     string
	MemoryLimit       string
}

// CreatePRJob creates a short-lived, locked-down Kubernetes Job that clones
// the PR branch and runs its test suite / HTTP server.
func (c *Client) CreatePRJob(ctx context.Context, spec JobSpec) (*batchv1.Job, error) {
	cpuReq, err := parseResource(spec.CPURequest)
	if err != nil {
		return nil, fmt.Errorf("parsing CPU request: %w", err)
	}
	memReq, err := parseResource(spec.MemoryRequest)
	if err != nil {
		return nil, fmt.Errorf("parsing memory request: %w", err)
	}
	cpuLim, err := parseResource(spec.CPULimit)
	if err != nil {
		return nil, fmt.Errorf("parsing CPU limit: %w", err)
	}
	memLim, err := parseResource(spec.MemoryLimit)
	if err != nil {
		return nil, fmt.Errorf("parsing memory limit: %w", err)
	}

	job := &batchv1.Job{
		ObjectMeta: metav1.ObjectMeta{
			Name:      spec.JobName,
			Namespace: c.namespace,
			Labels: map[string]string{
				"app":        "mergecheck",
				"component":  "pr-sandbox",
				"pr-number":  fmt.Sprintf("%d", spec.PRNumber),
				"repo-owner": spec.RepoOwner,
				"repo-name":  spec.RepoName,
			},
		},
		Spec: batchv1.JobSpec{
			ActiveDeadlineSeconds: &spec.ActiveDeadlineSec,
			BackoffLimit:          func() *int32 { i := int32(0); return &i }(),
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{
					Labels: map[string]string{
						"app": "mergecheck",
						"pr":  fmt.Sprintf("%d", spec.PRNumber),
					},
				},
				Spec: corev1.PodSpec{
					RestartPolicy:         corev1.RestartPolicyNever,
					ActiveDeadlineSeconds: &spec.ActiveDeadlineSec,
					SecurityContext: &corev1.PodSecurityContext{
						RunAsNonRoot: func() *bool { b := true; return &b }(),
						RunAsUser:    func() *int64 { i := int64(1000); return &i }(),
						RunAsGroup:   func() *int64 { i := int64(1000); return &i }(),
						FSGroup:      func() *int64 { i := int64(1000); return &i }(),
					},
					Containers: []corev1.Container{
						{
							Name:  "pr-sandbox",
							Image: spec.Image,
							Command: []string{
								"/bin/sh", "-c",
								fmt.Sprintf(
									"git clone -b %s --depth 1 https://x-access-token:%s@github.com/%s/%s.git /repo && cd /repo && go test ./...",
									spec.PRBranch, spec.GitHubToken, spec.RepoOwner, spec.RepoName,
								),
							},
							Resources: corev1.ResourceRequirements{
								Requests: corev1.ResourceList{
									corev1.ResourceCPU:    cpuReq,
									corev1.ResourceMemory: memReq,
								},
								Limits: corev1.ResourceList{
									corev1.ResourceCPU:    cpuLim,
									corev1.ResourceMemory: memLim,
								},
							},
							SecurityContext: &corev1.SecurityContext{
								AllowPrivilegeEscalation: func() *bool { b := false; return &b }(),
								Capabilities: &corev1.Capabilities{
									Drop: []corev1.Capability{"ALL"},
								},
								SeccompProfile: &corev1.SeccompProfile{
									Type: corev1.SeccompProfileTypeRuntimeDefault,
								},
							},
							Env: []corev1.EnvVar{
								{Name: "PR_NUMBER", Value: fmt.Sprintf("%d", spec.PRNumber)},
								{Name: "REPO_OWNER", Value: spec.RepoOwner},
								{Name: "REPO_NAME", Value: spec.RepoName},
								{Name: "GITHUB_TOKEN", Value: spec.GitHubToken},
							},
						},
					},
				},
			},
		},
	}

	created, err := c.clientset.BatchV1().Jobs(c.namespace).Create(ctx, job, metav1.CreateOptions{})
	if err != nil {
		return nil, fmt.Errorf("creating k8s Job: %w", err)
	}

	log.Printf("created Job %s for PR #%d (%s/%s)", spec.JobName, spec.PRNumber, spec.RepoOwner, spec.RepoName)
	return created, nil
}

// GetJob returns the status of a previously created Job.
func (c *Client) GetJob(ctx context.Context, name string) (*batchv1.Job, error) {
	return c.clientset.BatchV1().Jobs(c.namespace).Get(ctx, name, metav1.GetOptions{})
}

// DeleteJob deletes a Job by name.
func (c *Client) DeleteJob(ctx context.Context, name string) error {
	return c.clientset.BatchV1().Jobs(c.namespace).Delete(ctx, name, metav1.DeleteOptions{})
}

// parseResource parses a Kubernetes resource quantity string.
func parseResource(s string) (resource.Quantity, error) {
	return resource.ParseQuantity(s)
}

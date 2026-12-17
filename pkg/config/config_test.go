package config_test

import (
	"errors"
	"flag"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/spacecafe/go-parts/pkg/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func testFileSourceLoad(
	t *testing.T,
	source func(string) config.Source,
	validFile, invalidFile string,
) {
	t.Helper()

	type Config struct {
		Name string `yaml:"name"`
		Port int    `yaml:"port"`
	}

	type fields struct {
		Path string
	}

	type args struct {
		target any
	}

	tests := []struct {
		args    args
		name    string
		fields  fields
		wantErr bool
	}{
		{
			name:   "successful load",
			fields: fields{Path: validFile},
			args:   args{target: &Config{}},
		},
		{
			name:    "file not found",
			fields:  fields{Path: "non-existent"},
			args:    args{target: &Config{}},
			wantErr: true,
		},
		{
			name:    "invalid json content",
			fields:  fields{Path: invalidFile},
			args:    args{target: &Config{}},
			wantErr: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			s := source(tt.fields.Path)

			err := s.Load(tt.args.target)
			if tt.wantErr {
				assert.Error(t, err)
			} else {
				require.NoError(t, err)
			}
		})
	}
}

var errInvalidPort = errors.New("port must not be zero")

type MockConfig struct {
	Name    string `json:"name"     yaml:"name"`
	Port    int    `json:"port"     yaml:"port"`
	AltPort int    `json:"alt_port" yaml:"alt_port"`
}

func (c *MockConfig) Finalize() {
	c.AltPort = c.Port
}

func (c *MockConfig) SetDefaults() {
	c.Name = "default-app"
	c.Port = 8080
}

func (c *MockConfig) Validate() error {
	if c.Port == 0 {
		return errInvalidPort
	}

	return nil
}

// EmptyConfig sets no defaults at all, so New must hand back the plain zero value.
type EmptyConfig struct {
	Port int `json:"port" yaml:"port"`
}

func (c *EmptyConfig) SetDefaults() {}

func (c *EmptyConfig) Validate() error {
	if c.Port == 0 {
		return errInvalidPort
	}

	return nil
}

func TestLoad(t *testing.T) {
	tmpDir := t.TempDir()
	t.Chdir(tmpDir)

	// Create a test file.
	validFile := filepath.Join(tmpDir, "config.json")
	err := os.WriteFile(validFile, []byte(`{"name": "test-app", "port": 8080}`), 0o600)
	require.NoError(t, err)

	t.Setenv("APP_PORT", "9090")

	target := &MockConfig{}
	err = config.AutoLoad(target, "test-app", "APP", config.WithWorkingDir())
	require.NoError(t, err)
	assert.EqualExportedValues(t, &MockConfig{Name: "test-app", Port: 9090, AltPort: 9090}, target)

	// A second call must not panic on redefined flags.
	require.NoError(t, config.AutoLoad(&MockConfig{}, "test-app", "APP", config.WithWorkingDir()))
	require.NotNil(t, flag.Lookup("config"))
	require.NotNil(t, flag.Lookup("generate-template"))
}

func TestNew(t *testing.T) {
	t.Parallel()

	// New is generic over the config type, so each case wraps its own instantiation.
	tests := []struct {
		want    any
		newFunc func() any
		name    string
	}{
		{
			name: "defaults are applied",
			newFunc: func() any {
				return config.New[MockConfig]()
			},
			want: &MockConfig{Name: "default-app", Port: 8080, AltPort: 8080},
		},
		{
			name: "empty defaults leave the zero value untouched",
			newFunc: func() any {
				return config.New[EmptyConfig]()
			},
			want: &EmptyConfig{},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := tt.newFunc()

			assert.NotNil(t, got)
			assert.Equal(t, tt.want, got)
		})
	}

	// Each call must hand out a fresh instance, otherwise callers would share state.
	first := config.New[MockConfig]()
	second := config.New[MockConfig]()
	assert.NotSame(t, first, second)
}

func TestGenerateTemplate(t *testing.T) {
	t.Parallel()

	type args struct {
		target    config.Validatable
		filename  string
		envPrefix string
	}

	tests := []struct {
		compare func(t *testing.T, expected, actual string) bool
		args    args
		name    string
		want    string
	}{
		{
			equalString,
			args{target: &MockConfig{}, filename: "test.env"},
			"env config",
			"NAME=\nPORT=\nALT_PORT=\n",
		},
		{
			equalString,
			args{target: &MockConfig{}, filename: "test.env", envPrefix: "TEST"},
			"env prefixed config",
			"TEST_NAME=\nTEST_PORT=\nTEST_ALT_PORT=\n",
		},
		{
			equalJSON,
			args{target: &MockConfig{}, filename: "test.json"},
			"json config",
			`{"name":"default-app","port":8080,"alt_port":8080}`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			tmpDir := t.TempDir()
			filePath := filepath.Join(tmpDir, tt.args.filename)

			err := config.GenerateTemplate(tt.args.target, filePath, tt.args.envPrefix)
			require.NoError(t, err)
			require.FileExists(t, filePath)

			content, err := os.ReadFile(filePath)
			require.NoError(t, err)
			assert.True(t, tt.compare(t, tt.want, string(content)))
		})
	}
}

func equalString(t *testing.T, expected, actual string) bool {
	t.Helper()

	return assert.Equal(t, expected, actual)
}

func equalJSON(t *testing.T, expected, actual string) bool {
	t.Helper()

	return assert.JSONEq(t, expected, actual)
}

// unencodableConfig cannot be encoded as JSON, which makes the template writer fail.
type unencodableConfig struct {
	Callback func() `json:"callback"`
}

func (*unencodableConfig) Validate() error { return nil }

func TestGenerateTemplate_Errors(t *testing.T) {
	t.Parallel()

	t.Run("existing file is not overwritten", func(t *testing.T) {
		t.Parallel()

		filePath := filepath.Join(t.TempDir(), "prod.json")
		require.NoError(t, os.WriteFile(filePath, []byte(`{"name":"prod"}`), 0o600))

		err := config.GenerateTemplate(&MockConfig{}, filePath, "")
		require.ErrorIs(t, err, config.ErrTemplateCreate)
		require.ErrorIs(t, err, fs.ErrExist)

		content, err := os.ReadFile(filePath)
		require.NoError(t, err)
		assert.JSONEq(t, `{"name":"prod"}`, string(content))
	})

	t.Run("unsupported suffix leaves no file", func(t *testing.T) {
		t.Parallel()

		filePath := filepath.Join(t.TempDir(), "config.toml")

		require.ErrorIs(
			t,
			config.GenerateTemplate(&MockConfig{}, filePath, ""),
			config.ErrInvalidConfig,
		)
		assert.NoFileExists(t, filePath)
	})

	t.Run("encoding error is returned and file removed", func(t *testing.T) {
		t.Parallel()

		filePath := filepath.Join(t.TempDir(), "config.json")

		require.Error(t, config.GenerateTemplate(&unencodableConfig{}, filePath, ""))
		assert.NoFileExists(t, filePath)
	})
}

func TestLoad_Defaults(t *testing.T) {
	t.Parallel()

	t.Run("zero target gets defaults", func(t *testing.T) {
		t.Parallel()

		var target MockConfig

		require.NoError(t, config.Load(&target))
		assert.EqualExportedValues(
			t,
			MockConfig{Name: "default-app", Port: 8080, AltPort: 8080},
			target,
		)
	})

	t.Run("values set after New are kept", func(t *testing.T) {
		t.Parallel()

		target := config.New[MockConfig]()
		target.Port = 9000

		require.NoError(t, config.Load(target))
		assert.EqualExportedValues(
			t,
			MockConfig{Name: "default-app", Port: 9000, AltPort: 9000},
			*target,
		)
	})
}

func TestLoad_ValidationErrorKeepsChain(t *testing.T) {
	t.Parallel()

	target := config.New[MockConfig]()
	target.Port = 0

	err := config.Load(target)
	require.ErrorIs(t, err, config.ErrValidation)
	require.ErrorIs(t, err, errInvalidPort)
}

//nolint:paralleltest // Changes the working directory.
func TestAutoLoad_AllowUnknownFields(t *testing.T) {
	t.Chdir(t.TempDir())

	require.NoError(
		t,
		os.WriteFile("config.json", []byte(`{"name": "app", "port": 8080, "extra": 1}`), 0o600),
	)

	require.ErrorIs(
		t,
		config.AutoLoad(&MockConfig{}, "test-app", "APP", config.WithWorkingDir()),
		config.ErrInvalidConfig,
	)

	target := &MockConfig{}
	require.NoError(t, config.AutoLoad(
		target, "test-app", "APP", config.WithWorkingDir(), config.WithAllowUnknownFields(),
	))
	assert.Equal(t, "app", target.Name)
}

func TestMustValidate(t *testing.T) {
	t.Parallel()

	assert.NotPanics(t, func() { config.MustValidate(&MockConfig{Port: 8080}) })

	assert.PanicsWithError(
		t,
		"config: validation failed: *config_test.MockConfig: "+errInvalidPort.Error(),
		func() { config.MustValidate(&MockConfig{}) },
	)
}

func TestAutoLoad_WorkingDirIsOptIn(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	require.NoError(
		t,
		os.WriteFile("config.json", []byte(`{"name": "cwd-app", "port": 8080}`), 0o600),
	)

	target := &MockConfig{}
	require.NoError(t, config.AutoLoad(target, "test-app", "APP"))
	assert.Equal(t, "default-app", target.Name)

	target = &MockConfig{}
	require.NoError(t, config.AutoLoad(target, "test-app", "APP", config.WithWorkingDir()))
	assert.Equal(t, "cwd-app", target.Name)
}

//nolint:paralleltest // Replaces os.Args.
func TestAutoLoad_GenerateTemplate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "template.json")

	args := os.Args

	t.Cleanup(func() { os.Args = args })

	os.Args = []string{"app", "-generate-template=" + path}

	target := &MockConfig{}
	require.ErrorIs(t, config.AutoLoad(target, "test-app", "APP"), config.ErrTemplateGenerated)
	assert.FileExists(t, path)
}

type orderConfig struct {
	calls []string
}

func (c *orderConfig) Finalize() {
	c.calls = append(c.calls, "finalize")
}

func (c *orderConfig) SetDefaults() {
	c.calls = append(c.calls, "defaults")
}

func (c *orderConfig) Validate() error {
	c.calls = append(c.calls, "validate")

	return nil
}

type recordSource struct{ calls *[]string }

func (s recordSource) GenerateTemplate(any, io.Writer) error {
	return nil
}

func (s recordSource) Load(any) error {
	*s.calls = append(*s.calls, "source")

	return nil
}

func TestLoad_FinalizeRunsBetweenSourcesAndValidate(t *testing.T) {
	t.Parallel()

	cfg := &orderConfig{}
	require.NoError(t, config.Load(cfg, recordSource{calls: &cfg.calls}))
	assert.Equal(t, []string{"defaults", "source", "finalize", "validate"}, cfg.calls)
}

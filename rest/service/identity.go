package service

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"hash"
	"reflect"
	"time"

	"github.com/RedHatInsights/chrome-service-backend/config"
	"github.com/RedHatInsights/chrome-service-backend/rest/database"
	"github.com/RedHatInsights/chrome-service-backend/rest/models"
	"github.com/RedHatInsights/chrome-service-backend/rest/util"

	"gorm.io/datatypes"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type IntercomApp string
type IntercomPayload struct {
	Prod string `json:"prod,omitempty"`
	Dev  string `json:"dev,omitempty"`
}

const (
	OpenShift           IntercomApp = "openshift"
	Acs                 IntercomApp = "acs"
	Ansible             IntercomApp = "ansible"
	AnsibleDashboard    IntercomApp = "ansibleDashboard"
	AutomationHub       IntercomApp = "automationHub"
	AutomationAnalytics IntercomApp = "automationAnalytics"
	DBAAS               IntercomApp = "dbaas"
	ActivationKeys      IntercomApp = "activationKeys"
	Advisor             IntercomApp = "advisor"
	Compliance          IntercomApp = "compliance"
	Connector           IntercomApp = "connector"
	ContentSources      IntercomApp = "contentSources"
	Dashboard           IntercomApp = "dashboard"
	ImageBuilder        IntercomApp = "imageBuilder"
	Inventory           IntercomApp = "inventory"
	Malware             IntercomApp = "malware"
	Patch               IntercomApp = "patch"
	Policies            IntercomApp = "policies"
	Registration        IntercomApp = "registration"
	Remediations        IntercomApp = "remediations"
	Ros                 IntercomApp = "ros"
	Vulnerability       IntercomApp = "vulnerability"
)

func (ib IntercomApp) IsValidApp() error {
	switch ib {
	case OpenShift, Ansible, Acs, AnsibleDashboard, AutomationHub, AutomationAnalytics, DBAAS, ActivationKeys, Advisor, Compliance, Connector, ContentSources, Dashboard, ImageBuilder, Inventory, Malware, Patch, Policies, Registration, Remediations, Ros, Vulnerability:
		return nil
	}

	return fmt.Errorf("invalid intercom bundle string. Expected one like %s, got %s", OpenShift, ib)
}

func parseUserBundles(user models.UserIdentity) (map[string]bool, error) {
	bundles := make(map[string]bool)
	// make sure not to potentially marshal nil to map
	if user.VisitedBundles == nil {
		return bundles, nil
	}
	err := json.Unmarshal(user.VisitedBundles, &bundles)
	return bundles, err
}

// Get user data complete with it's related tables.
func GetUserIdentityData(user models.UserIdentity) (models.UserIdentity, error) {
	var favoritePages []models.FavoritePage
	err := database.DB.Model(&user).Association("FavoritePages").Find(&favoritePages)

	user.FavoritePages = favoritePages
	return user, err
}

// Set visited bundle
func AddVisitedBundle(user models.UserIdentity, bundle string) (models.UserIdentity, error) {
	var stored models.UserIdentity
	err := database.DB.Transaction(func(tx *gorm.DB) error {
		// The request identity can be stale. Lock and reload the database row so
		// writers on any replica merge into the most recently committed value.
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Select("id", "visited_bundles").First(&stored, user.ID).Error; err != nil {
			return err
		}
		bundles, err := parseUserBundles(stored)
		if err != nil {
			return err
		}
		if bundles == nil {
			bundles = make(map[string]bool)
		}
		bundles[bundle] = true
		updated, err := json.Marshal(bundles)
		if err != nil {
			return err
		}
		stored.VisitedBundles = updated
		return tx.Model(&stored).Update("visited_bundles", stored.VisitedBundles).Error
	})
	if err != nil {
		return user, err
	}
	user.VisitedBundles = stored.VisitedBundles
	util.UsersCache.Delete(user.AccountId)
	return user, nil
}

func GetVisitedBundles(user models.UserIdentity) (map[string]bool, error) {
	return parseUserBundles(user)
}

// Create the user object and add the row if not already in DB
func CreateIdentity(userId string, skipCache bool) (models.UserIdentity, error) {
	return util.UsersCache.GetOrLoad(userId, skipCache, func() (models.UserIdentity, error) {
		identity := models.UserIdentity{
			AccountId:        userId,
			FirstLogin:       true,
			DayOne:           true,
			LastLogin:        time.Now(),
			LastVisitedPages: datatypes.NewJSONType([]models.VisitedPage{}),
			FavoritePages:    []models.FavoritePage{},
			SelfReport:       models.SelfReport{},
			VisitedBundles:   nil,
			ActiveWorkspace:  "default",
		}
		err := json.Unmarshal([]byte(`{}`), &identity.VisitedBundles)
		if err != nil {
			return models.UserIdentity{}, err
		}
		err = database.DB.Where("account_id = ?", userId).FirstOrCreate(&identity).Error
		return identity, err
	})
}

func encodeKey(namespace string, userId string) (string, error) {
	var intercomHash hash.Hash
	var err error
	c := config.Get()
	v := reflect.ValueOf(c.IntercomConfig)
	key := reflect.Indirect(v).FieldByName(string(namespace))
	if key.IsValid() {
		intercomHash = hmac.New(sha256.New, []byte(key.String()))
		_, err = intercomHash.Write([]byte(userId))
		if err != nil {
			return "", err
		}
		return hex.EncodeToString(intercomHash.Sum(nil)), nil
	}

	// is not a valid key, do not encode
	return "", nil
}

func GetUserIntercomHash(userId string, namespace IntercomApp) (IntercomPayload, error) {
	err := namespace.IsValidApp()
	response := IntercomPayload{}
	if err != nil {
		return response, nil
	}
	devNamespace := fmt.Sprintf("%s_dev", namespace)

	prodKey, err := encodeKey(string(namespace), userId)
	if err != nil {
		return response, err
	}
	response.Prod = prodKey

	devKey, err := encodeKey(devNamespace, userId)

	if err != nil {
		return response, err
	}
	response.Dev = devKey
	return response, nil
}

func UpdateUserPreview(identity *models.UserIdentity, preview bool) error {
	identity.UIPreview = preview
	return database.DB.Model(identity).Update("ui_preview", preview).Error
}

func MarkPreviewSeen(identity *models.UserIdentity) error {
	return database.DB.Model(identity).Updates(models.UserIdentity{UIPreviewSeen: true}).Error
}

func UpdateActiveWorkspace(identity *models.UserIdentity, workspace string) error {
	identity.ActiveWorkspace = workspace
	err := database.DB.Model(identity).Update("active_workspace", workspace).Error

	// The request identity may predate another write to this row.
	if err == nil {
		util.UsersCache.Delete(identity.AccountId)
	}

	return err
}
